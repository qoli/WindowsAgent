// Command windows-runtime builds a private runtime and pairs it with AssistGUI.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/bootstrap"
	"github.com/qoli/WindowsAgent/internal/releasecatalog"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	value, err := run(ctx, os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err = json.NewEncoder(os.Stdout).Encode(value); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) (any, error) {
	if len(args) == 0 {
		return nil, errors.New("usage: windows-runtime discover | build --out DIR | verify --dir DIR | install|repair --dir DIR --pin SHA256 [--endpoint IP:PORT --expires UNIX] [--enable-sftp]")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	var dir, pin, endpoint string
	var expires int64
	var dirty, sftp bool
	switch args[0] {
	case "build":
		fs.StringVar(&dir, "out", "", "new runtime directory outside the checkout")
		fs.BoolVar(&dirty, "allow-dirty", false, "record an explicitly reviewed modified checkout")
	case "discover":
	case "verify":
		fs.StringVar(&dir, "dir", "", "runtime directory")
	case "install", "repair":
		fs.StringVar(&dir, "dir", "", "verified runtime directory")
		fs.StringVar(&pin, "pin", "", "public certificate SHA-256 copied from the intended PC")
		fs.StringVar(&endpoint, "endpoint", "", "explicit private IPv4:port from AssistGUI instead of Bonjour")
		fs.Int64Var(&expires, "expires", 0, "expiry in Unix seconds from AssistGUI")
		fs.BoolVar(&sftp, "enable-sftp", false, "request an additional SFTP service, subject to PC approval")
	default:
		return nil, errors.New("unknown runtime command")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return nil, err
	}
	if fs.NArg() != 0 {
		return nil, errors.New("unexpected positional arguments")
	}
	if args[0] == "discover" {
		return bootstrap.Discover(ctx)
	}
	if dir == "" {
		return nil, errors.New("choose a private runtime directory")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	switch args[0] {
	case "build":
		return build(ctx, dir, dirty)
	case "verify":
		return bootstrap.Verify(dir)
	}
	if !ruleinventory.ValidHash(pin) {
		return nil, errors.New("supply the full public pin from AssistGUI")
	}
	t := bootstrap.Ticket{Address: endpoint, Pin: pin, Expires: expires}
	if endpoint == "" && expires == 0 {
		list, err := bootstrap.Discover(ctx)
		if err != nil {
			return nil, err
		}
		t, err = selectTicket(pin, list)
		if err != nil {
			return nil, err
		}
	}
	return bootstrap.Submit(ctx, t, dir, args[0], sftp, func(code string) {
		fmt.Fprintf(os.Stderr, "Enter %s on the intended Windows PC to approve %s at %s. Check the build identity before approving.\n", code, args[0], t.Address)
	})
}

func selectTicket(pin string, list []bootstrap.Candidate) (bootstrap.Ticket, error) {
	var t bootstrap.Ticket
	for _, c := range list {
		if len(c.ID) != 12 || !strings.HasPrefix(pin, c.ID) {
			continue
		}
		if t.Address != "" {
			return bootstrap.Ticket{}, errors.New("ambiguous discovery, use the endpoint from the intended PC")
		}
		t = bootstrap.Ticket{Address: c.Address, Pin: pin, Expires: c.Expires}
	}
	if _, err := netip.ParseAddrPort(t.Address); err != nil {
		return t, errors.New("no matching Bonjour service, use the endpoint and expiry from AssistGUI")
	}
	return t, nil
}

func revision(ctx context.Context, allowDirty bool) (string, error) {
	git := func(args ...string) (string, error) {
		c := exec.CommandContext(ctx, "git", args...)
		c.Stderr = os.Stderr
		b, err := c.Output()
		return strings.TrimSpace(string(b)), err
	}
	id, err := git("rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	changes, err := git("status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return "", err
	}
	if changes != "" {
		if !allowDirty {
			return "", errors.New("review modified checkout before using --allow-dirty")
		}
		id += "-dirty"
	}
	return "git-" + id, nil
}

func build(ctx context.Context, dir string, allowDirty bool) (releasecatalog.Catalog, error) {
	var empty releasecatalog.Catalog
	rev, err := revision(ctx, allowDirty)
	if err != nil {
		return empty, err
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		return empty, err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(dir)
		}
	}()
	for _, a := range releasecatalog.Specs() {
		ld := "-X main.version=" + rev
		if a.Subsystem == releasecatalog.SubsystemGUI {
			ld = "-H=windowsgui " + ld
		}
		pkg := "./cmd/" + strings.TrimSuffix(a.Name, ".exe")
		work := "."
		if a.Name == "windows-tailscale-adapter.exe" {
			work = "runtimes/tailscale-adapter"
			pkg = "."
		}
		cmd := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-buildvcs=false", "-trimpath", "-ldflags", ld, "-o", filepath.Join(dir, a.Name), pkg)
		cmd.Dir = work
		cmd.Stderr = os.Stderr
		cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0", "GODEBUG=http2client=0")
		if err = cmd.Run(); err != nil {
			return empty, fmt.Errorf("build %s: %w", a.Name, err)
		}
	}
	after, err := revision(ctx, allowDirty)
	if err != nil || after != rev {
		return empty, errors.New("checkout identity changed during build")
	}
	c, err := releasecatalog.Generate(dir, rev)
	if err != nil {
		return empty, err
	}
	if err = bootstrap.WriteMetadata(dir, c); err != nil {
		return empty, err
	}
	result, err := bootstrap.Verify(dir)
	ok = err == nil
	return result, err
}
