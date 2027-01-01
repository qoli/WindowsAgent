// The standalone LAN viewer never proxies WindowsAgent. One authenticated
// producer replaces the current map in memory. Browser clients are read-only.
package main

import (
	"bytes"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/qoli/WindowsAgent/Rules/PathOfExileSteam.exe/Tools/navigation/feed"
	"golang.org/x/net/websocket"
)

type viewer struct {
	key    []byte
	mu     sync.Mutex
	latest []byte
	at     int64
	notify chan struct{}
	slots  chan struct{}
}

var areaID = regexp.MustCompile(`^[A-Za-z0-9_]{0,96}$`)

func newViewer(key []byte) *viewer {
	return &viewer{key: key, notify: make(chan struct{}), slots: make(chan struct{}, 24)}
}

func (v *viewer) publish(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" || r.Header.Get("Content-Type") != "application/json" ||
		r.ContentLength <= 0 || r.ContentLength > feed.MaxBody || len(r.Header.Get("X-Map-Signature")) != 64 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, feed.MaxBody))
	if err != nil || !hmac.Equal([]byte(feed.Signature(v.key, b)), []byte(r.Header.Get("X-Map-Signature"))) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var f feed.Frame
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&f) != nil || dec.Decode(new(any)) != io.EOF || f.Version != feed.Version ||
		!areaID.MatchString(f.Area) || !areaID.MatchString(f.From) || !areaID.MatchString(f.Status) ||
		f.Status == "" || len(f.Tiles) > 512 || (f.Status == "live") != (f.Player != nil) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	age := time.Since(time.UnixMilli(f.At))
	if f.At <= v.at || age < -3*time.Second || age > 5*time.Second {
		w.WriteHeader(http.StatusConflict)
		return
	}
	v.latest, v.at = b, f.At
	close(v.notify)
	v.notify = make(chan struct{})
	w.WriteHeader(http.StatusNoContent)
}

func (v *viewer) snapshot() ([]byte, chan struct{}) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if time.Since(time.UnixMilli(v.at)) > 4*time.Second {
		return []byte(`{"status":"offline","at":0,"version":"poe2-map-v9/1"}`), v.notify
	}
	return v.latest, v.notify
}

func (v *viewer) watch(c *websocket.Conn) {
	defer c.Close()
	c.MaxPayloadBytes = 64
	done := make(chan struct{})
	go func() {
		// A close frame, unexpected client message or read error ends this subscription.
		defer close(done)
		var in []byte
		_ = websocket.Message.Receive(c, &in)
	}()
	// Timer ticks may fall just before the producer publishes. Do not push
	// the previous terrain twice. Still send heartbeats to idle viewers.
	var last []byte
	var sent time.Time
	for {
		data, next := v.snapshot()
		if !bytes.Equal(last, data) || time.Since(sent) >= 2*time.Second {
			_ = c.SetWriteDeadline(time.Now().Add(3 * time.Second))
			if websocket.Message.Send(c, string(data)) != nil {
				return
			}
			last, sent = data, time.Now()
		}
		select {
		case <-done:
			return
		case <-next:
		case <-time.After(time.Second):
		}
	}
}

func (v *viewer) routes(dist, catalog string) http.Handler {
	decoder := filepath.Join(filepath.Dir(catalog), "decoder")
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/feed", v.publish)
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		b, _ := v.snapshot()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	})
	mux.HandleFunc("GET /api/campaign", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		http.ServeFile(w, r, catalog)
	})
	mux.HandleFunc("GET /api/live", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "http://"+r.Host {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		select {
		case v.slots <- struct{}{}:
			defer func() { <-v.slots }()
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		websocket.Handler(v.watch).ServeHTTP(w, r)
	})
	image := regexp.MustCompile(`^g[1-6]_[a-z0-9_]+-[0-9_x]+\.jpg$`)
	mux.HandleFunc("GET /decoder/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !image.MatchString(name) && name != "LICENSE.txt" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "private, max-age=3600")
		http.ServeFile(w, r, filepath.Join(decoder, name))
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, filepath.Join(dist, "index.html")) })
	asset := regexp.MustCompile(`^[a-zA-Z0-9_-]+\.(js|css)$`)
	mux.HandleFunc("GET /assets/{name}", func(w http.ResponseWriter, r *http.Request) {
		n := r.PathValue("name")
		if !asset.MatchString(n) {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(dist, "assets", n))
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remote, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !feed.Private(remote.Addr()) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; connect-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'")
		mux.ServeHTTP(w, r)
	})
}

func main() {
	addr := flag.String("listen", "0.0.0.0:8799", "LAN viewer (IPv4)")
	dist := flag.String("ui", "ui/dist", "built Vite directory")
	campaign := flag.String("campaign", "", "path to the generated public area index")
	secret := flag.String("key", "", "private 32-byte producer key file")
	flag.Parse()
	key, err := os.ReadFile(*secret)
	if err != nil || len(key) != 32 {
		log.Fatal("expected a private 32-byte key")
	}
	catalog, err := os.ReadFile(*campaign)
	if err != nil || !json.Valid(catalog) {
		log.Fatal("expected campaign JSON")
	}
	if _, err = os.Stat(filepath.Join(*dist, "index.html")); err != nil {
		log.Fatal("build the map UI first")
	}
	listener, err := net.Listen("tcp4", *addr)
	if err != nil {
		log.Fatal(err)
	}
	s := http.Server{
		Handler:           newViewer(key).routes(*dist, *campaign),
		ReadHeaderTimeout: 4 * time.Second,
		ReadTimeout:       8 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8192,
	}
	log.Printf("V9 map viewer listening on %s", listener.Addr())
	if err = s.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
