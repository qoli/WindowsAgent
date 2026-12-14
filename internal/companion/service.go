package companion

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// Serve binds both HTTP listeners before reporting readiness. A failed
// listener terminates the process. Broken content remains a publication error.
func Serve(ctx context.Context, listen, health string, handler http.Handler) error {
	addr, err := netip.ParseAddrPort(health)
	if err != nil || addr.Addr() != netip.MustParseAddr("127.0.0.1") {
		return errors.New("Companion health requires 127.0.0.1 and port")
	}
	target, err := netip.ParseAddrPort(listen)
	if err != nil || (!target.Addr().IsUnspecified() && !trusted(target.Addr())) {
		return errors.New("invalid Companion listen address")
	}
	public, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	defer public.Close()
	local, err := net.Listen("tcp4", health)
	if err != nil {
		return err
	}
	defer local.Close()
	return serve(ctx, public, local, handler)
}

func serve(ctx context.Context, public, local net.Listener, handler http.Handler) error {
	check := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.RequestURI != "/healthz" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		healthOK(w)
	})
	service := &http.Server{Handler: handler, ReadTimeout: 5 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8192, ErrorLog: log.New(io.Discard, "", 0)}
	monitor := &http.Server{Handler: check, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 4096}
	results := make(chan error, 2)
	go func() { results <- service.Serve(public) }()
	go func() { results <- monitor.Serve(local) }()
	var err error
	remaining := 2
	select {
	case <-ctx.Done():
	case err = <-results:
		remaining--
	}
	monitor.Close()
	service.Close()
	for ; remaining > 0; remaining-- {
		<-results
	}
	return err
}
