package codexremote

import (
	"context"
	"encoding/json"
	"log"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
)

type response struct {
	ID     *uint64         `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

// Client has a single issuing goroutine. A separate reader handles relay
// framing and pings even between RPCs. Notifications and approvals are left
// entirely to Desktop. Only explicitly queried public items may reach F9.
type Client struct {
	conn     *websocket.Conn
	wire     *stream
	target   Binding
	replies  chan response
	done     chan struct{}
	readErr  error
	next     uint64
	planned  bool
	expected string
}

func (c *Controller) Bind(ctx context.Context, b Binding) error {
	client, err := c.connect(ctx, b)
	if err != nil {
		return err
	}
	defer client.Close()
	next := c.state
	next.Binding = b
	return c.persist(next)
}

func (c *Controller) Connect(ctx context.Context) (*Client, error) {
	return c.connect(ctx, c.state.Binding)
}

func (c *Controller) connect(ctx context.Context, b Binding) (*Client, error) {
	if !b.valid() {
		return nil, Code("remote_binding_required")
	}
	hosts, err := c.Hosts(ctx)
	if err != nil {
		return nil, err
	}
	idx := slices.IndexFunc(hosts, func(h Host) bool { return h.Fingerprint == b.Host })
	if idx < 0 {
		return nil, Code("remote_host_not_found")
	}
	if !hosts[idx].Online {
		return nil, Code("remote_host_offline")
	}
	env := hosts[idx].environment
	ws, err := c.socket(ctx)
	if err != nil {
		return nil, err
	}
	r := &Client{conn: ws, wire: newStream(c.state.Client, env), target: b, replies: make(chan response, 1), done: make(chan struct{})}
	go r.read()
	if err = r.initialize(ctx); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

func (r *Client) initialize(ctx context.Context) error {
	var info struct {
		OS string `json:"platformOs"`
	}
	if err := r.call(ctx, "initialize", map[string]any{
		"clientInfo":   map[string]string{"name": clientName, "version": "1.0.0"},
		"capabilities": map[string]bool{"experimentalApi": true},
	}, &info); err != nil {
		return err
	}
	if !identifier(info.OS, 64) {
		return Code("remote_host_unverified")
	}
	if err := r.send(ctx, []byte(`{"method":"initialized"}`)); err != nil {
		return err
	}
	var host struct {
		Env    string `json:"environmentId"`
		Status string `json:"status"`
	}
	if err := r.call(ctx, "remoteControl/status/read", map[string]any{}, &host); err != nil {
		return err
	}
	if host.Env != r.wire.peer.Env {
		return Code("remote_host_mismatch")
	}
	if host.Status != "connected" {
		return Code("remote_host_offline")
	}
	_, err := r.status(ctx)
	return err
}

func (r *Client) read() {
	defer close(r.done)
	for {
		ctx := context.Background()
		var cancel context.CancelFunc
		if len(r.wire.partial) > 0 {
			deadline := time.Now().Add(15 * time.Second)
			for _, a := range r.wire.partial {
				if a.expires.Before(deadline) {
					deadline = a.expires
				}
			}
			ctx, cancel = context.WithDeadline(ctx, deadline)
		}
		_, raw, err := r.conn.Read(ctx)
		if cancel != nil {
			cancel()
		}
		if err != nil {
			r.readErr = Code("remote_connection_lost")
			if ctx.Err() == context.DeadlineExceeded {
				r.readErr = Code("remote_fragment_timeout")
			}
			return
		}
		body, err := r.wire.receive(raw, time.Now())
		if err != nil {
			r.readErr = err
			return
		}
		if body == nil {
			continue
		}
		var header struct {
			Method string `json:"method"`
		}
		if decode(body, &header) != nil {
			r.readErr = Code("invalid_rpc_message")
			return
		}
		if header.Method != "" {
			continue
		}
		var reply response
		if json.Unmarshal(body, &reply) != nil || reply.ID == nil {
			r.readErr = Code("rpc_response_mismatch")
			return
		}
		select {
		case r.replies <- reply:
		default:
			r.readErr = Code("rpc_response_mismatch")
			return
		}
	}
}

func (r *Client) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = r.send(ctx, nil)
	_ = r.conn.CloseNow()
	<-r.done
}

func (r *Client) send(ctx context.Context, body []byte) error {
	frames, err := r.wire.packets(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	for _, frame := range frames {
		if r.conn.Write(ctx, websocket.MessageText, frame) != nil {
			return Code("remote_connection_lost")
		}
	}
	return nil
}

func (r *Client) call(ctx context.Context, method string, params map[string]any, out any) (err error) {
	// Only record local method names and timings. A delayed history read is
	// recoverable. A timed-out turn submission must first be reconciled.
	started := time.Now()
	defer func() {
		elapsed := time.Since(started)
		if err != nil || elapsed >= 3*time.Second {
			outcome := "ok"
			if err != nil {
				outcome = ErrorCode(err)
			}
			log.Printf("remote rpc=%s durationMs=%d outcome=%s", method, elapsed.Milliseconds(), outcome)
		}
	}()
	select {
	case <-r.done:
		return r.readErr
	default:
	}
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	r.next++
	req, err := json.Marshal(map[string]any{"id": r.next, "method": method, "params": params})
	if err != nil {
		return Code("invalid_rpc_message")
	}
	if err = r.send(ctx, req); err != nil {
		return err
	}
	select {
	case res := <-r.replies:
		if *res.ID != r.next {
			return Code("rpc_response_mismatch")
		}
		if len(res.Error) > 0 || len(res.Result) == 0 || res.Result[0] != '{' || json.Unmarshal(res.Result, out) != nil {
			return Code("codex_" + strings.ReplaceAll(method, "/", "_") + "_failed")
		}
		return nil
	case <-ctx.Done():
		return Code("rpc_timeout")
	case <-r.done:
		return r.readErr
	}
}

func (r *Client) status(ctx context.Context) (string, error) {
	var result struct {
		Thread struct {
			ID        string `json:"id"`
			Ephemeral bool   `json:"ephemeral"`
			CanAccept *bool  `json:"canAcceptDirectInput"`
			Source    string `json:"threadSource"`
			Parent    string `json:"parentThreadId"`
			Status    struct {
				Type string `json:"type"`
			} `json:"status"`
		} `json:"thread"`
	}
	if err := r.call(ctx, "thread/read", map[string]any{"threadId": r.target.Thread, "includeTurns": false}, &result); err != nil {
		return "", err
	}
	t := result.Thread
	if t.ID != r.target.Thread || t.Ephemeral || (t.CanAccept != nil && !*t.CanAccept) || (t.Source != "" && t.Source != "user") || t.Parent != "" {
		return "", Code("invalid_codex_destination")
	}
	if t.Status.Type != "active" && t.Status.Type != "idle" {
		return "", Code("shared_target_not_loaded")
	}
	return t.Status.Type, nil
}

type Turn struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	CompletedAt *int64 `json:"completedAt"`
}

func (r *Client) Turns(ctx context.Context) ([]Turn, error) {
	var result struct {
		Data []Turn `json:"data"`
	}
	if err := r.call(ctx, "thread/turns/list", map[string]any{
		"threadId": r.target.Thread, "limit": 4, "sortDirection": "desc", "itemsView": "summary", "deferImages": true,
	}, &result); err != nil {
		return nil, err
	}
	if result.Data == nil || len(result.Data) > 4 {
		return nil, Code("invalid_codex_turns")
	}
	seen := map[string]bool{}
	for _, t := range result.Data {
		if !ValidUUID(t.ID) || seen[t.ID] || t.Status == "" {
			return nil, Code("invalid_turn")
		}
		seen[t.ID] = true
	}
	return result.Data, nil
}

// Plan authorizes at most one Submit. The empty expected turn means idle.
func (r *Client) Plan(ctx context.Context) (string, error) {
	r.planned = false
	status, err := r.status(ctx)
	if err != nil {
		return "", err
	}
	r.expected = ""
	if status == "active" {
		turns, err := r.Turns(ctx)
		if err != nil {
			return "", err
		}
		if len(turns) == 0 || turns[0].Status != "inProgress" {
			return "", Code("active_turn_unconfirmed")
		}
		r.expected = turns[0].ID
	}
	r.planned = true
	return r.expected, nil
}

// There is deliberately no image, attachment, queue, resume or arbitrary tool
// argument here. A lost reply must be reconciled by reading existing items.
func (r *Client) Submit(ctx context.Context, expected, clientID, text string) (string, error) {
	ok := r.planned
	r.planned = false
	if !ok || r.expected != expected || !ValidUUID(clientID) || text == "" || !utf8.ValidString(text) {
		return "", Code("wrong_submission")
	}
	params := map[string]any{
		"threadId": r.target.Thread, "clientUserMessageId": clientID,
		"input": []map[string]any{{"type": "text", "text": text, "text_elements": []any{}}},
	}
	if expected != "" {
		params["expectedTurnId"] = expected
		var result struct {
			ID string `json:"turnId"`
		}
		if err := r.call(ctx, "turn/steer", params, &result); err != nil {
			return "", err
		}
		if result.ID != expected {
			return "", Code("steer_turn_changed")
		}
		return expected, nil
	}
	var result struct {
		Turn Turn `json:"turn"`
	}
	if err := r.call(ctx, "turn/start", params, &result); err != nil {
		return "", err
	}
	if !ValidUUID(result.Turn.ID) {
		return "", Code("invalid_turn")
	}
	return result.Turn.ID, nil
}

// Item excludes command output, reasoning and tool parameters. It is only a
// projection of public messages, message boundaries and viewed image paths.
type Item struct {
	ID, Type, ClientID, Text, Phase, Path string
}

func (r *Client) Items(ctx context.Context, turn string) ([]Item, error) {
	if !ValidUUID(turn) {
		return nil, Code("invalid_turn")
	}
	var result struct {
		Data []struct {
			Turn string `json:"turnId"`
			Item struct {
				ID        string          `json:"id"`
				Type      string          `json:"type"`
				ClientID  string          `json:"clientId"`
				Content   json.RawMessage `json:"content"`
				Phase     string          `json:"phase"`
				Path      string          `json:"path"`
				Text      string          `json:"text"`
				Namespace string          `json:"namespace"`
				Name      string          `json:"name"`
			} `json:"item"`
		} `json:"data"`
	}
	if err := r.call(ctx, "thread/items/list", map[string]any{
		"threadId": r.target.Thread, "turnId": turn, "limit": 100, "sortDirection": "desc", "deferImages": true,
		"deferOutput": map[string]bool{"commandExecution": true, "mcpToolCall": true},
	}, &result); err != nil {
		return nil, err
	}
	if result.Data == nil || len(result.Data) > 100 {
		return nil, Code("invalid_codex_items")
	}
	items := make([]Item, 0, len(result.Data))
	for _, v := range result.Data {
		if v.Turn != turn || v.Item.Type == "" {
			return nil, Code("unexpected_turn")
		}
		i := v.Item
		out := Item{ID: i.ID, Type: i.Type}
		switch i.Type {
		case "userMessage":
			out.ClientID = i.ClientID
			var parts []struct{ Type, Text string }
			if json.Unmarshal(i.Content, &parts) == nil && len(parts) == 1 && parts[0].Type == "text" {
				out.Text = parts[0].Text
			}
		case "imageView":
			out.Path = i.Path
		case "agentMessage":
			out.Text, out.Phase = i.Text, i.Phase
		case "functionCallOutput":
			if i.Namespace == "codex_app" && i.Name == "send_message_to_thread" {
				out.Type = "boundary"
			}
		}
		items = append(items, out)
	}
	slices.Reverse(items)
	return items, nil
}
