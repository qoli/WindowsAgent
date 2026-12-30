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
	"net/netip"
	"net/url"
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
	origin    string
	transport *http.Transport
	record    Record
	cursor    *Point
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
	if len(st.ActiveInvocations) > 0 {
		return ErrRuleBusy
	}
	return nil
}

// Bind refreshes the applicable Rule at every foreground transition, even
// when the next proposal will use only a literal pointer operation.
func (w *Windows) Bind(ctx context.Context, h evidencepull.Header) error {
	if err := w.installed(ctx, h); err != nil {
		return err
	}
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

func checkInvocation(v invocation.Invocation, path string) bool {
	switch v.State {
	case invocation.StateRunning, invocation.StateCancelling, invocation.StateCompleted, invocation.StateFailed, invocation.StateCancelled:
	default:
		return false
	}
	if v.ActionID != pointerID || v.Runtime != rules.WindowsPointerActionRuntimeV1 || v.Watch == nil || v.Watch.ContentType != "application/x-ndjson" ||
		v.Watch.URL != path+"/events?after="+strconv.FormatUint(v.Watch.AfterCursor, 10) {
		return false
	}
	return v.Stop == nil || v.Stop.Method == "POST" && v.Stop.URL == path+"/stop"
}

func (w *Windows) pointer(ctx context.Context, h evidencepull.Header, req pointeraction.DirectClickRequest, accepted func(string) error) (pointeraction.DirectClickResult, error) {
	var result pointeraction.DirectClickResult
	req.ExpectedForeground = identity(h)
	req.SchemaVersion = pointeraction.DirectSchemaVersion
	if req.Validate() != nil {
		return result, ErrStatus
	}
	var v invocation.Invocation
	header, err := w.request(ctx, "POST", "/v1/pointer-inputs/invoke", req, 202, &v)
	if err != nil {
		return result, err
	}
	id := v.InvocationID
	path := "/v1/action-invocations/" + id
	if !invocationID.MatchString(id) || len(header.Values("Location")) != 1 || header.Get("Location") != path || !checkInvocation(v, path) {
		return result, ErrStatus
	}
	// A stop request is bounded and targets only the invocation we just
	// accepted. It never establishes that an uncertain click was undone.
	terminal := false
	canStop := v.Stop != nil
	defer func() {
		if terminal || !canStop {
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var status invocation.Invocation
		_, err := w.request(cleanup, "POST", path+"/stop", nil, 202, &status)
		_ = w.record("input.stop", map[string]any{"invocationId": id, "requested": err == nil && status.InvocationID == id, "state": status.State})
	}()
	if err = w.record("input.accepted", v); err != nil {
		return result, err
	}
	if accepted != nil {
		if err = accepted(id); err != nil {
			return result, err
		}
	}
	poll, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	for {
		var status invocation.Invocation
		if _, err = w.request(poll, "GET", path, nil, 200, &status); err != nil {
			return result, err
		}
		if status.InvocationID != id || !checkInvocation(status, path) || *status.Watch != *v.Watch {
			return result, ErrStatus
		}
		switch status.State {
		case invocation.StateRunning, invocation.StateCancelling:
			select {
			case <-poll.Done():
				return result, poll.Err()
			case <-time.After(40 * time.Millisecond):
			}
		case invocation.StateCompleted, invocation.StateCancelled, invocation.StateFailed:
			terminal = true
			if err = w.record("input.result", status); err != nil {
				return result, err
			}
			if status.State != invocation.StateCompleted || status.Error != "" || status.ErrorCode != "" {
				return result, ErrReceipt
			}
			return decodePointer(status.Output, h, req)
		default:
			return result, ErrStatus
		}
	}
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

func decodePointer(b []byte, h evidencepull.Header, req pointeraction.DirectClickRequest) (pointeraction.DirectClickResult, error) {
	var out pointeraction.DirectClickResult
	if !present(b, "screenX", "screenY") || json.Unmarshal(b, &out) != nil || out.SchemaVersion != 1 || out.Foreground != req.ExpectedForeground || out.Operation != req.Operation ||
		out.CoordinateSpace != "native-primary-screen" || out.ScreenWidth != h.Width || out.ScreenHeight != h.Height ||
		out.ScreenX < 0 || out.ScreenX >= h.Width || out.ScreenY < 0 || out.ScreenY >= h.Height || out.HoldMS != int64(req.HoldMS) {
		return out, ErrReceipt
	}
	state := req.Operation == windowsinput.PointerStateOperation
	if state {
		if out.Backend != "getcursorpos-getasynckeystate" || out.Button != "" {
			return out, ErrReceipt
		}
	} else {
		button := "LEFT"
		if req.Operation == windowsinput.PointerRightClickOperation {
			button = "RIGHT"
		}
		if out.Backend != "sendinput-pointer" || out.Button != button || out.ScreenX != *req.X || out.ScreenY != *req.Y {
			return out, ErrReceipt
		}
	}
	obs := out.Observed
	if obs == nil {
		if state || req.Operation == windowsinput.PointerRightClickOperation {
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

func (w *Windows) Preflight(ctx context.Context, h evidencepull.Header) error {
	if err := w.installed(ctx, h); err != nil {
		return err
	}
	out, err := w.pointer(ctx, h, pointeraction.DirectClickRequest{Operation: windowsinput.PointerStateOperation}, nil)
	if err != nil {
		return err
	}
	p := Point{out.ScreenX, out.ScreenY}
	if w.cursor != nil && p != *w.cursor {
		return ErrCursor
	}
	w.cursor = &p
	return nil
}

func (w *Windows) Dispatch(ctx context.Context, h evidencepull.Header, c Call, accepted func(Submission) error) (Receipt, error) {
	if c.Protocol != ToolProtocol || !c.Op.Pointer() || c.Guard != reference(h) {
		return Receipt{}, ErrReceipt
	}
	op := pointeraction.OperationClickScreen
	if c.Op == Right {
		op = windowsinput.PointerRightClickOperation
	}
	var sub Submission
	_, err := w.pointer(ctx, h, pointeraction.DirectClickRequest{Operation: op, X: &c.Point.X, Y: &c.Point.Y, HoldMS: 60}, func(id string) error {
		sub = Submission{Call: c, Invocation: id}
		return accepted(sub)
	})
	if err != nil {
		return Receipt{}, err
	}
	w.cursor = &c.Point
	return Receipt{Submission: sub, State: invocation.StateCompleted}, nil
}
