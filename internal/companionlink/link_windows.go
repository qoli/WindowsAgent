//go:build windows

package companionlink

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// The pipe name is local installation state. LAN requests cannot select a
// path, session, account, TCP port or alternate service.
func endpoint(data string) (string, string, error) {
	var session uint32
	if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &session); err != nil {
		return "", "", err
	}
	if session == 0 {
		return "", "", errors.New("interactive session required")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", "", err
	}
	sid := user.User.Sid.String()
	name := fmt.Sprintf(`\\.\pipe\WindowsAgent.Companion.v1.%s.%d.%s`, sid, session, digest([]byte(strings.ToLower(filepath.Clean(data))))[:24])
	return name, "D:P(A;;GA;;;" + sid + ")", nil
}

func listenPrivate(data string) (net.Listener, error) {
	name, acl, err := endpoint(data)
	if err != nil {
		return nil, err
	}
	return winio.ListenPipe(name, &winio.PipeConfig{SecurityDescriptor: acl, InputBufferSize: 16384, OutputBufferSize: 16384})
}

func dialPrivate(ctx context.Context, data string) (net.Conn, error) {
	name, _, err := endpoint(data)
	if err != nil {
		return nil, err
	}
	return winio.DialPipeContext(ctx, name)
}
