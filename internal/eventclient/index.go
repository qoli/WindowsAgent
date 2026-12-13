package eventclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/qoli/WindowsAgent/internal/eventstream"
)

func cursorStatus(status int, body []byte) error {
	switch status {
	case http.StatusGone:
		return fmt.Errorf("%w: %s", eventstream.ErrCursorExpired, strings.TrimSpace(string(body)))
	case http.StatusConflict:
		return fmt.Errorf("%w: %s", eventstream.ErrCursorAhead, strings.TrimSpace(string(body)))
	}
	return fmt.Errorf("event query returned HTTP %d: %s", status, strings.TrimSpace(string(body)))
}

func (c *Client) readIndex(ctx context.Context, path string, target any) error {
	if c == nil || ctx == nil {
		return errors.New("event client and context are required")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v1/events/"+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	response, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("read event index: %w", err)
	}
	defer response.Body.Close()
	const max = 2*eventstream.MaxEventBytes + 1024
	data, err := io.ReadAll(io.LimitReader(response.Body, max+1))
	if err != nil {
		return err
	}
	if len(data) > max {
		return errors.New("event index response exceeds bound")
	}
	if response.StatusCode != http.StatusOK {
		return cursorStatus(response.StatusCode, data)
	}
	return decodeStrict(data, target)
}

type cursorResponse struct {
	LastSequence uint64 `json:"lastSequence"`
}

func (c *Client) LastSequence(ctx context.Context) (uint64, error) {
	var result cursorResponse
	err := c.readIndex(ctx, "cursor", &result)
	return result.LastSequence, err
}
func (c *Client) CheckCursor(ctx context.Context, after uint64) error {
	var result cursorResponse
	return c.readIndex(ctx, "cursor?after="+strconv.FormatUint(after, 10), &result)
}

func (c *Client) LookupAction(ctx context.Context, id string) (*eventstream.ActionEvents, error) {
	var result *eventstream.ActionEvents
	if err := c.readIndex(ctx, "actions?id="+url.QueryEscape(id), &result); err != nil {
		return nil, err
	}
	return result, nil
}
func (c *Client) PendingActions(ctx context.Context, after string) ([]string, error) {
	var ids []string
	if err := c.readIndex(ctx, "actions?pendingAfter="+url.QueryEscape(after), &ids); err != nil {
		return nil, err
	}
	if ids == nil || len(ids) > eventstream.DefaultReplayLimit {
		return nil, errors.New("invalid pending Action page")
	}
	for _, id := range ids {
		if id <= after || eventstream.ValidateStreamName(id) != nil {
			return nil, errors.New("invalid pending Action identity")
		}
		after = id
	}
	return ids, nil
}
