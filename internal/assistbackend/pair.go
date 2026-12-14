package assistbackend

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/qoli/WindowsAgent/internal/bootstrap"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
)

// Pair is the private duplex pipe for a single WinUI operation. The only
// frontend inputs are a local address and the operator's comparison code.
// Closing stdin before consent withdraws the invitation.
func Pair(parent context.Context, input io.Reader, output io.Writer) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	in := bufio.NewScanner(input)
	in.Buffer(make([]byte, 128), 128)
	if !in.Scan() {
		return errors.New("missing setup address")
	}
	host := in.Text()
	lans, err := bootstrap.Interfaces()
	if err != nil {
		return err
	}
	var lan bootstrap.LAN
	for _, v := range lans {
		if v.IP.String() == host {
			lan = v
			break
		}
	}
	if !lan.IP.IsValid() {
		return errors.New("choose an available private IPv4 interface")
	}
	base, err := dataDirectory()
	if err != nil {
		return err
	}
	root := filepath.Join(base, "setup")
	if err = os.MkdirAll(root, 0700); err != nil {
		return err
	}
	if err = ruleinventory.Directory(root); err != nil {
		return err
	}
	s, err := bootstrap.Open(lan.IP)
	if err != nil {
		return err
	}
	defer s.Close()
	answer := make(chan string, 1)
	go func() {
		if !in.Scan() {
			cancel()
			return
		}
		answer <- strings.ToLower(strings.TrimSpace(in.Text()))
	}()
	out := json.NewEncoder(output)
	withdraw, advertiseErr := bootstrap.Advertise(s.Ticket, lan)
	if advertiseErr == nil {
		defer withdraw()
	}
	if err = out.Encode(struct {
		Event   string           `json:"event"`
		Ticket  bootstrap.Ticket `json:"ticket"`
		Bonjour bool             `json:"bonjour"`
	}{"listening", s.Ticket, advertiseErr == nil}); err != nil {
		return err
	}
	var digest string
	err = s.Serve(ctx, root, withdraw, func(approval context.Context, o bootstrap.Offer) (string, error) {
		if err := out.Encode(struct {
			Event      string `json:"event"`
			Operation  string `json:"operation"`
			Version    string `json:"version"`
			EnableSFTP bool   `json:"enableSftp"`
		}{"approval", o.Operation, o.Catalog.Version, o.EnableSFTP}); err != nil {
			return "", err
		}
		select {
		case code := <-answer:
			return code, nil
		case <-approval.Done():
			return "", approval.Err()
		}
	}, func(ctx context.Context, dir string, o bootstrap.Offer) error {
		digest = o.Digest()
		if err := out.Encode(map[string]string{"event": "applying"}); err != nil {
			return err
		}
		return elevate(ctx, filepath.Base(dir), o)
	})
	if err != nil {
		return fmt.Errorf("setup: %w", err)
	}
	return out.Encode(map[string]string{"event": "installed", "digest": digest})
}
