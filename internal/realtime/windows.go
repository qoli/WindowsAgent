package realtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/invocation"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/strictjson"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

var (
	ErrOrigin   = errors.New("REALTIME_INVALID_WINDOWS_ORIGIN")
	ErrHost     = errors.New("REALTIME_WINDOWS_UNAVAILABLE")
	ErrStatus   = errors.New("REALTIME_WINDOWS_PROTOCOL")
	ErrRuleBusy = errors.New("REALTIME_RULE_BUSY")
	ErrCursor   = errors.New("REALTIME_CURSOR_CONFLICT")
)

const pointerID = "windows/direct-pointer-input"

// Windows only speaks to an existing WindowsAgent. Evidence acquisition
// and recording authority stay on separate channels.
type Windows struct {
	origin       string
	transport    *http.Transport
	record       Record
	cursor       *Point
	catalogEpoch uint64
}

type Record func(event string, data any) error

func NewWindows(origin string, record Record) (*Windows, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.String() != origin || record == nil {
		return nil, ErrOrigin
	}
	transport := &http.Transport{DialContext: privateDial, MaxResponseHeaderBytes: 64 << 10, IdleConnTimeout: 15 * time.Second}
	return &Windows{origin: origin, transport: transport, record: record}, nil
}

func privateDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, ErrOrigin
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, ErrHost
	}
	for _, candidate := range ips {
		ip := candidate.Unmap()
		if ip.Zone() != "" || !(ip.IsLoopback() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip)) {
			return nil, ErrOrigin
		}
	}
	var d net.Dialer
	return d.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
}

func (w *Windows) Close() { w.transport.CloseIdleConnections() }

// RoundTrip does not follow redirects. A POST has no replay body, even on
// a broken pooled connection. Never poll an address supplied by the peer.
func (w *Windows) request(ctx context.Context, method, path string, body any, code int, target any) (http.Header, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var data io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, ErrStatus
		}
		data = io.NopCloser(bytes.NewReader(b))
	}
	req, err := http.NewRequestWithContext(ctx, method, w.origin+path, data)
	if err != nil {
		return nil, ErrOrigin
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := w.transport.RoundTrip(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, ErrOrigin) {
			return nil, ErrOrigin
		}
		return nil, ErrHost
	}
	defer resp.Body.Close()
	if resp.StatusCode != code {
		return nil, fmt.Errorf("%w: HTTP %d", ErrStatus, resp.StatusCode)
	}
	const limit = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(raw) > limit || strictjson.Validate(raw) != nil || json.Unmarshal(raw, target) != nil {
		return nil, ErrStatus
	}
	return resp.Header, nil
}

func (w *Windows) installed(ctx context.Context, h evidencepull.Header) error {
	return w.inventory(ctx, h, false)
}
func (w *Windows) inventory(ctx context.Context, h evidencepull.Header, forInput bool) error {
	src := h.Source
	if src.RuleStatus == "unmatched" {
		// Rule IDs are canonical and the status route is case sensitive.
		// Check every installed name so a case variant cannot look absent.
		var list rules.InstallationList
		if _, err := w.request(ctx, "GET", "/v1/rules", nil, 200, &list); err != nil {
			return err
		}
		if list.Rules == nil {
			return ErrBinding
		}
		for _, rule := range list.Rules {
			if rule.RuleID == "" || strings.EqualFold(rule.RuleID, h.ForegroundExecutable) {
				return ErrBinding
			}
		}
		return nil
	}
	var st rules.InstalledStatus
	if _, err := w.request(ctx, "GET", "/v1/rules/"+url.PathEscape(src.RuleID)+"/status", nil, 200, &st); err != nil {
		return err
	}
	if st.RuleID != src.RuleID || st.Generation != src.Generation || st.SchemaVersion != rules.SchemaVersion || !st.SupportsExpectedRule || st.ActiveInvocations == nil {
		return ErrBinding
	}
	if forInput && len(st.ActiveInvocations) > 0 {
		return ErrRuleBusy
	}
	return nil
}

// Refresh the applicable catalog before the first input of each epoch.
// The Evidence producer never waits for a Windows HTTP request.
func (w *Windows) catalog(ctx context.Context, h evidencepull.Header) error {
	if h.Source.RuleStatus == "unmatched" {
		return nil
	}
	var cat struct {
		RuleID     string            `json:"ruleId"`
		Generation string            `json:"generation"`
		Actions    []json.RawMessage `json:"actions"`
	}
	if _, err := w.request(ctx, "GET", "/v3/rules/"+url.PathEscape(h.Source.RuleID)+"/actions", nil, 200, &cat); err != nil {
		return err
	}
	if cat.RuleID != h.Source.RuleID || cat.Generation != h.Source.Generation || cat.Actions == nil {
		return ErrBinding
	}
	return nil
}

type inputEndpoint struct {
	action, runtime, path string
}

var pointerEndpoint = inputEndpoint{pointerID, rules.WindowsPointerActionRuntimeV1, "/v1/pointer-inputs/invoke"}
var keyEndpoint = inputEndpoint{"windows/direct-key-input", rules.WindowsKeyActionRuntimeV1, "/v1/key-inputs/invoke"}

func (e inputEndpoint) matches(v invocation.Invocation, path string) bool {
	switch v.State {
	case invocation.StateRunning, invocation.StateCancelling, invocation.StateCompleted, invocation.StateFailed, invocation.StateCancelled:
	default:
		return false
	}
	if v.ActionID != e.action || v.Runtime != e.runtime || v.RuleID != "" || v.RuleVersion != nil ||
		v.Watch == nil || v.Watch.ContentType != "application/x-ndjson" ||
		v.Watch.URL != path+"/events?after="+strconv.FormatUint(v.Watch.AfterCursor, 10) {
		return false
	}
	return v.Stop == nil || v.Stop.Method == "POST" && v.Stop.URL == path+"/stop"
}

func (w *Windows) poll(ctx context.Context, e inputEndpoint, path string, initial invocation.Invocation) (invocation.Invocation, error) {
	for {
		var status invocation.Invocation
		if _, err := w.request(ctx, "GET", path, nil, 200, &status); err != nil {
			return status, err
		}
		if status.InvocationID != initial.InvocationID || !e.matches(status, path) || *status.Watch != *initial.Watch {
			return status, ErrStatus
		}
		if status.State != invocation.StateRunning && status.State != invocation.StateCancelling {
			return status, nil
		}
		select {
		case <-ctx.Done():
			return status, ctx.Err()
		case <-time.After(40 * time.Millisecond):
		}
	}
}

// Stop only our validated invocation. Wait for the Windows release path to
// finish under a separate deadline. Even a successful stop cannot undo input.
func (w *Windows) stop(e inputEndpoint, path string, v invocation.Invocation) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var status invocation.Invocation
	_, err := w.request(ctx, "POST", path+"/stop", nil, 202, &status)
	if err == nil && (status.InvocationID != v.InvocationID || !e.matches(status, path) || *status.Watch != *v.Watch) {
		err = ErrStatus
	}
	logErr := w.record("input.stop", map[string]any{"invocationId": v.InvocationID, "requested": err == nil, "state": status.State})
	if err != nil {
		return errors.Join(err, logErr)
	}
	if status.State == invocation.StateRunning || status.State == invocation.StateCancelling {
		status, err = w.poll(ctx, e, path, v)
		if err != nil {
			return errors.Join(err, logErr)
		}
	}
	status.Output = nil
	if status.State == invocation.StateFailed {
		err = ErrReceipt
	}
	return errors.Join(err, logErr, w.record("input.stopped", status))
}

// Cancellation can win before the write. Once the POST is on the wire,
// keep the bounded response read alive to recover the invocation ID and
// stop a hold even if the caller cancels before Windows returns 202.
func (w *Windows) submit(ctx context.Context, e inputEndpoint, req any, v *invocation.Invocation) (http.Header, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	post, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	unlink := context.AfterFunc(ctx, cancel)
	defer unlink()
	post = httptrace.WithClientTrace(post, &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				unlink()
			}
		},
	})
	return w.request(post, "POST", e.path, req, 202, v)
}

// One write, one correlated acceptance and one validated terminal result.
// Keep malformed peer output out of the journal, especially on text input.
func (w *Windows) input(ctx context.Context, e inputEndpoint, req any, timeout time.Duration, accepted func(string) error, validate func([]byte) error) (retErr error) {
	var v invocation.Invocation
	header, err := w.submit(ctx, e, req, &v)
	if err != nil {
		return err
	}
	id := v.InvocationID
	path := "/v1/action-invocations/" + id
	if !invocationID.MatchString(id) || len(header.Values("Location")) != 1 || header.Get("Location") != path || !e.matches(v, path) {
		return ErrStatus
	}
	terminal := false
	defer func() {
		if !terminal && v.Stop != nil {
			retErr = errors.Join(retErr, w.stop(e, path, v))
		}
	}()
	v.Output = nil
	if err = w.record("input.accepted", v); err != nil {
		return err
	}
	if accepted != nil {
		if err = accepted(id); err != nil {
			return err
		}
	}
	pointer, _ := req.(pointeraction.DirectClickRequest)
	ownsKeys := e == keyEndpoint || pointer.Chord != nil
	if ownsKeys && (v.Execution.Completion != rules.CompletionStream || v.Execution.Lifecycle != rules.LifecycleLinear ||
		!v.Execution.Interruptible || (v.State == invocation.StateRunning || v.State == invocation.StateCancelling) && v.Stop == nil) {
		return ErrStatus
	}
	poll, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	status, err := w.poll(poll, e, path, v)
	if err != nil {
		return err
	}
	terminal = true
	if status.State != invocation.StateCompleted || status.Error != "" || status.ErrorCode != "" || status.ErrorStage != "" ||
		ownsKeys && (status.Execution != v.Execution || status.Stop != nil) {
		err = ErrReceipt
	} else {
		err = validate(status.Output)
	}
	if err != nil {
		status.Output = nil
	}
	return errors.Join(err, w.record("input.result", status))
}

func (w *Windows) pointer(ctx context.Context, h evidencepull.Header, req pointeraction.DirectClickRequest, accepted func(string) error) (pointeraction.DirectClickResult, error) {
	var result pointeraction.DirectClickResult
	req.ExpectedForeground = identity(h)
	req.SchemaVersion = pointeraction.DirectSchemaVersion
	if req.Validate() != nil {
		return result, ErrStatus
	}
	err := w.input(ctx, pointerEndpoint, req, 6*time.Second, accepted, func(b []byte) error {
		var err error
		result, err = decodePointer(b, h, req)
		return err
	})
	return result, err
}

// Require presence even for fields whose zero value could look legitimate
// (coordinates on an edge and three released mouse buttons).
func present(b []byte, keys ...string) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(b, &fields) != nil {
		return false
	}
	for _, k := range keys {
		if len(fields[k]) == 0 || bytes.Equal(fields[k], []byte("null")) {
			return false
		}
	}
	return true
}

// Strict transport already rejects duplicate fields. Require the exact v1
// shape, including false scan flags, without case aliases or echoed text.
func exactReceipt(raw []byte, out any) bool {
	canonical, err := json.Marshal(out)
	var got, want map[string]any
	return err == nil && json.Unmarshal(raw, &got) == nil && json.Unmarshal(canonical, &want) == nil && reflect.DeepEqual(got, want)
}

func decodePointer(b []byte, h evidencepull.Header, req pointeraction.DirectClickRequest) (pointeraction.DirectClickResult, error) {
	var out pointeraction.DirectClickResult
	if !present(b, "screenX", "screenY") || json.Unmarshal(b, &out) != nil || out.SchemaVersion != 1 || out.Foreground != req.ExpectedForeground || out.Operation != req.Operation ||
		out.CoordinateSpace != "native-primary-screen" || out.ScreenWidth != h.Width || out.ScreenHeight != h.Height ||
		out.ScreenX < 0 || out.ScreenX >= h.Width || out.ScreenY < 0 || out.ScreenY >= h.Height || out.HoldMS != int64(req.HoldMS) {
		return out, ErrReceipt
	}
	state := req.Operation == windowsinput.PointerStateOperation
	if req.Chord == nil && out.Modified != nil {
		return out, ErrReceipt
	}
	if state {
		if out.Backend != "getcursorpos-getasynckeystate" || out.Button != "" {
			return out, ErrReceipt
		}
	} else {
		button := "LEFT"
		if req.Operation == windowsinput.PointerRightClickOperation {
			button = "RIGHT"
		}
		if req.Chord != nil {
			button = req.Chord.Button
			if !out.Modified.Matches(*req.Chord) || !exactReceipt(b, out) {
				return out, ErrReceipt
			}
		}
		if out.Backend != "sendinput-pointer" || out.Button != button || out.ScreenX != *req.X || out.ScreenY != *req.Y {
			return out, ErrReceipt
		}
	}
	obs := out.Observed
	if obs == nil {
		if state || req.Operation == windowsinput.PointerRightClickOperation || req.Chord != nil {
			return out, ErrReceipt
		}
		return out, nil
	}
	var entry struct {
		Observed json.RawMessage `json:"observed"`
	}
	if json.Unmarshal(b, &entry) != nil || !present(entry.Observed, "x", "y", "leftDown", "middleDown", "rightDown") || obs.SampledAt.IsZero() {
		return out, ErrReceipt
	}
	if obs.X != out.ScreenX || obs.Y != out.ScreenY || obs.LeftDown || obs.RightDown || obs.MiddleDown {
		return out, ErrCursor
	}
	return out, nil
}

func (w *Windows) Preflight(ctx context.Context, h evidencepull.Header, op Operation) error {
	if !op.input() || h.Source == nil {
		return ErrStatus
	}
	if err := w.inventory(ctx, h, true); err != nil {
		return err
	}
	if w.catalogEpoch != h.Source.Epoch {
		if err := w.catalog(ctx, h); err != nil {
			return err
		}
		w.catalogEpoch = h.Source.Epoch
	}
	if op.Keyboard() {
		return nil
	}
	out, err := w.pointer(ctx, h, pointeraction.DirectClickRequest{Operation: windowsinput.PointerStateOperation}, nil)
	if err != nil {
		return err
	}
	p := Point{out.ScreenX, out.ScreenY}
	w.cursor = &p
	return nil
}

func (w *Windows) Dispatch(ctx context.Context, h evidencepull.Header, c Call, accepted func(Submission) error) (Receipt, error) {
	if c.Protocol != ToolProtocol || c.ID == "" || !c.Op.input() || h.Source == nil || c.Guard != reference(h) || accepted == nil ||
		c.Op != ModClick && c.ModifiedInput != (ModifiedInput{}) {
		return Receipt{}, ErrReceipt
	}
	var sub Submission
	accept := func(id string) error {
		sub = Submission{Call: c, Invocation: id}
		return accepted(sub)
	}
	if c.Op.Keyboard() {
		if c.Point != (Point{}) || !c.KeyInput.valid(c.Op) {
			return Receipt{}, ErrReceipt
		}
		if err := w.keyboard(ctx, h, c, accept); err != nil {
			return Receipt{}, err
		}
	} else {
		if c.KeyInput != (KeyInput{}) {
			return Receipt{}, ErrReceipt
		}
		req := pointeraction.DirectClickRequest{X: &c.Point.X, Y: &c.Point.Y, HoldMS: tapMS}
		switch c.Op {
		case Click:
			req.Operation = pointeraction.OperationClickScreen
		case Right:
			req.Operation = windowsinput.PointerRightClickOperation
		case ModClick:
			chord := c.ModifiedInput.chord()
			if !chord.Valid() {
				return Receipt{}, ErrReceipt
			}
			req.Operation, req.Chord = windowsinput.PointerModifiedClickOperation, &chord
		default:
			return Receipt{}, ErrReceipt
		}
		if _, err := w.pointer(ctx, h, req, accept); err != nil {
			return Receipt{}, err
		}
		w.cursor = &c.Point
	}
	return Receipt{Submission: sub, State: invocation.StateCompleted}, nil
}
