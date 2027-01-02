package modelapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/coder/websocket"

	"github.com/qoli/WindowsAgent/internal/qwen4"
)

type serverEvent struct {
	Type    string `json:"type"`
	Session struct {
		Model string `json:"model"`
	} `json:"session"`
	Response apiResult `json:"response"`
}

func (g *generator) disconnect() {
	if g.conn != nil {
		g.conn.CloseNow()
		g.conn = nil
	}
}

func (g *generator) receive(ctx context.Context) (serverEvent, error) {
	var event serverEvent
	kind, b, err := g.conn.Read(ctx)
	if err != nil {
		return event, socketError(err)
	}
	if kind != websocket.MessageText || json.Unmarshal(b, &event) != nil || event.Type == "" {
		return event, errProtocol
	}
	if event.Type == "error" {
		return event, errRejected
	}
	return event, nil
}

func socketError(err error) error {
	switch websocket.CloseStatus(err) {
	case -1:
		return connectionError(err)
	case websocket.StatusNormalClosure, websocket.StatusGoingAway, websocket.StatusNoStatusRcvd, websocket.StatusServiceRestart:
		return qwen4.ErrModelTransport
	default:
		return errRejected
	}
}

func (g *generator) connect(ctx context.Context) error {
	addr := g.config.Endpoint + "?model=" + url.QueryEscape(g.config.Model)
	conn, resp, err := websocket.Dial(ctx, addr, &websocket.DialOptions{
		HTTPClient: g.client, HTTPHeader: http.Header{"Authorization": []string{"Bearer " + g.key}},
	})
	if err != nil {
		if resp != nil {
			return fmt.Errorf("%w: WebSocket HTTP %d", errRejected, resp.StatusCode)
		}
		return connectionError(err)
	}
	g.conn = conn
	g.conn.SetReadLimit(8 << 20)
	ev, err := g.receive(ctx)
	if err != nil {
		return err
	}
	if ev.Type != "session.created" {
		return errProtocol
	}
	return g.verifyModel(ev.Session.Model)
}

func (g *generator) socket(ctx context.Context, b []byte) (result apiResult, err error) {
	// Revocation can interrupt Read after a successful write. Close that
	// connection so a late response cannot become the next turn's answer.
	defer func() {
		if err != nil {
			g.disconnect()
		}
	}()
	if g.conn == nil {
		if err = g.connect(ctx); err != nil {
			return result, err
		}
	}
	if err = g.conn.Write(ctx, websocket.MessageText, b); err != nil {
		return result, socketError(err)
	}
	var id string
	for {
		ev, e := g.receive(ctx)
		if e != nil {
			return result, e
		}
		switch ev.Type {
		case "response.created":
			if id != "" || ev.Response.ID == "" {
				return result, errProtocol
			}
			id = ev.Response.ID
		case "response.done":
			if id == "" || ev.Response.ID != id {
				return result, errProtocol
			}
			if ev.Response.Model != "" && ev.Response.Model != g.resolved {
				return result, errModel
			}
			return ev.Response, nil
		}
	}
}
