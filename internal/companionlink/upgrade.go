package companionlink

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"time"
)

const upgradePath = "/v1/companion"
const protocol = "windowsagent-companion/1"

var sharedNetwork = netip.MustParsePrefix("100.64.0.0/10")

// Attach reuses the Agent's network boundary. Never expose a general CONNECT
// proxy: an exact, bodyless Upgrade can only reach the local session pipe.
func Attach(data string, next http.Handler) http.Handler {
	slots := make(chan struct{}, 16)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != upgradePath {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		addr := peer.Addr().Unmap()
		if err != nil || !(addr.IsLoopback() || addr.IsPrivate() || sharedNetwork.Contains(addr)) {
			http.Error(w, "COMPANION_LAN_REQUIRED", http.StatusForbidden)
			return
		}
		if r.Method != "GET" || r.ProtoMajor != 1 || r.ProtoMinor != 1 || r.RequestURI != upgradePath || r.ContentLength != 0 ||
			len(r.TransferEncoding) != 0 || len(r.Header.Values("Connection")) != 1 || !strings.EqualFold(r.Header.Get("Connection"), "Upgrade") ||
			len(r.Header.Values("Upgrade")) != 1 || r.Header.Get("Upgrade") != protocol {
			http.Error(w, "COMPANION_UPGRADE_REQUIRED", http.StatusBadRequest)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "COMPANION_BUSY", http.StatusServiceUnavailable)
			return
		}
		if !filepath.IsAbs(data) {
			http.Error(w, "COMPANION_UNAVAILABLE", 503)
			return
		}
		pin, err := PublicIdentity(data)
		if err != nil {
			http.Error(w, "COMPANION_IDENTITY_UNAVAILABLE", 503)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		local, err := dialPrivate(ctx, data)
		cancel()
		if err != nil {
			http.Error(w, "COMPANION_UNAVAILABLE", 503)
			return
		}
		defer local.Close()
		peerConn, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			http.Error(w, "COMPANION_UPGRADE_UNAVAILABLE", 500)
			return
		}
		defer peerConn.Close()
		if buf.Reader.Buffered() != 0 {
			return
		}
		deadline := time.Now().Add(45 * time.Second)
		if peerConn.SetDeadline(deadline) != nil || local.SetDeadline(deadline) != nil {
			return
		}
		if _, err = fmt.Fprintf(buf, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: %s\r\nCompanion-Certificate-SHA256: %s\r\nCache-Control: no-store\r\n\r\n", protocol, pin); err != nil || buf.Flush() != nil {
			return
		}
		bridge(peerConn, local)
	})
}

func bridge(peer, local net.Conn) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(local, peer)
		local.Close()
	}()
	_, _ = io.Copy(peer, local)
	peer.Close()
	local.Close()
	<-done
}
