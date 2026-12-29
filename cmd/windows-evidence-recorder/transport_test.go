package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestEndpointsStopTogether(t *testing.T) {
	for _, tc := range []string{"shutdown", "listener failure"} {
		t.Run(tc, func(t *testing.T) {
			var endpoints []endpoint
			for range 2 {
				l, err := net.Listen("tcp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer l.Close()
				s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(204)
				})}
				endpoints = append(endpoints, endpoint{s, l})
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- serve(ctx, endpoints) }()
			client := &http.Client{Transport: &http.Transport{}, Timeout: 3 * time.Second}
			defer client.CloseIdleConnections()
			for _, ep := range endpoints {
				res, err := client.Get("http://" + ep.listener.Addr().String())
				if err != nil {
					t.Fatal(err)
				}
				res.Body.Close()
				if res.StatusCode != 204 {
					t.Fatal(res.Status)
				}
			}
			if tc == "shutdown" {
				cancel()
			} else {
				endpoints[1].listener.Close()
			}
			select {
			case err := <-done:
				if tc == "shutdown" && err != nil || tc != "shutdown" && !errors.Is(err, net.ErrClosed) {
					t.Fatal("unexpected serve result", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("servers still running")
			}
			if res, err := client.Get("http://" + endpoints[0].listener.Addr().String()); err == nil {
				res.Body.Close()
				t.Fatal("partial service survived")
			}
		})
	}
}
