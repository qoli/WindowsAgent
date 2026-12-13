package actionprojection

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"time"
)

type Status struct {
	Status         string `json:"status"`
	PID            int    `json:"pid"`
	Connected      bool   `json:"streamConnected"`
	Cursor         uint64 `json:"cursor"`
	FailedSequence uint64 `json:"failedSequence,omitempty"`
	Reason         string `json:"reason,omitempty"`
	WindowAgeMS    *int64 `json:"windowAgeMs,omitempty"`
}

// WindowTick is called on the UI thread after a successful refresh.
// A quiet event stream is healthy. A stalled window is not.
func (c *Consumer) WindowTick() {
	c.mu.Lock()
	c.lastPaint = time.Now()
	c.mu.Unlock()
}

// SetAddressUnavailable reports an unassigned Web listener address without
// changing the configured interface or treating it as a stream failure.
func (c *Consumer) SetAddressUnavailable(unavailable bool) {
	c.mu.Lock()
	c.addressUnavailable = unavailable
	c.mu.Unlock()
}

func (c *Consumer) State() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := Status{Status: "ok", PID: os.Getpid(), Connected: c.connected, Cursor: c.cursor, FailedSequence: c.rejected}
	var age time.Duration
	if !c.lastPaint.IsZero() {
		age = time.Since(c.lastPaint)
		ms := age.Milliseconds()
		s.WindowAgeMS = &ms
	}
	switch {
	case c.rejected != 0:
		s.Status = "blocked"
		s.Reason = "event_rejected"
	case c.addressUnavailable:
		s.Status = "blocked"
		s.Reason = "listen_address_unavailable"
	case age > 3*time.Second:
		s.Status = "degraded"
		s.Reason = "window_unresponsive"
	case !c.connected:
		s.Status = "degraded"
		s.Reason = "stream_disconnected"
	}
	return s
}

func (c *Consumer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" || r.URL.RequestURI() != "/healthz" {
		http.NotFound(w, r)
		return
	}
	s := c.State()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if s.Status != "ok" {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	_ = json.NewEncoder(w).Encode(s)
}

// Listen serves only health metadata. It never exposes replay, input or
// control routes, even when the main Web interface listens on the LAN.
func (c *Consumer) Listen(address string) (func(), error) {
	a, err := netip.ParseAddrPort(address)
	if err != nil || !a.Addr().IsLoopback() || a.Port() == 0 {
		return nil, errors.New("health-listen requires an explicit loopback address and port")
	}
	l, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	server := &http.Server{Handler: c, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 4096}
	go func() {
		if err := server.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
			c.logger.Error(c.name+"_health_failed", "error", err)
		}
	}()
	return func() { _ = server.Close() }, nil
}
