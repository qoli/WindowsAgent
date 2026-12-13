//go:build !windows

package companionlink

import (
	"context"
	"net"
	"path/filepath"
)

// Portable loop for contract tests. Never listen on a network interface.
func listenPrivate(data string) (net.Listener, error) {
	return net.Listen("unix", filepath.Join(identity(data), "service.sock"))
}

func dialPrivate(ctx context.Context, data string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(identity(data), "service.sock"))
}
