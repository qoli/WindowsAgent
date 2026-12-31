//go:build windows && amd64

package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/qoli/WindowsAgent/internal/codexremote"
	"github.com/qoli/WindowsAgent/internal/intent"
	"github.com/qoli/WindowsAgent/internal/rulefs"
	"golang.org/x/sys/windows"
)

// Console management reads from the parent console, never redirected stdin.
type terminal struct{ in, out windows.Handle }

func console() (terminal, error) {
	attach := windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole")
	attach.Call(0xffffffff) // ATTACH_PARENT_PROCESS
	open := func(name string) (windows.Handle, error) {
		return windows.CreateFile(windows.StringToUTF16Ptr(name), windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	}
	in, err := open("CONIN$")
	if err != nil {
		return terminal{}, err
	}
	out, err := open("CONOUT$")
	if err != nil {
		windows.CloseHandle(in)
		return terminal{}, err
	}
	return terminal{in, out}, nil
}
func (t terminal) print(format string, args ...any) {
	chars := utf16.Encode([]rune(fmt.Sprintf(format, args...) + "\r\n"))
	var n uint32
	windows.WriteConsole(t.out, &chars[0], uint32(len(chars)), &n, nil)
}
func (t terminal) read(prompt string) (string, error) {
	const failed = codexremote.Code("local_console_required")
	var mode uint32
	if windows.GetConsoleMode(t.in, &mode) != nil {
		return "", failed
	}
	flags := mode | windows.ENABLE_LINE_INPUT | windows.ENABLE_PROCESSED_INPUT | windows.ENABLE_ECHO_INPUT
	if windows.SetConsoleMode(t.in, flags) != nil {
		return "", failed
	}
	defer windows.SetConsoleMode(t.in, mode)
	t.print("%s", prompt)
	var input [128]uint16
	defer clear(input[:])
	var n uint32
	if windows.ReadConsole(t.in, &input[0], uint32(len(input)), &n, nil) != nil || n == 0 || n == uint32(len(input)) || input[n-1] != '\n' {
		return "", failed
	}
	return strings.TrimSpace(string(utf16.Decode(input[:n]))), nil
}

func (t terminal) manage(ctx context.Context, dir, command string) error {
	if command != "--remote-status" {
		lock, err := rulefs.Lock(dir, "instance.lock", true, false)
		if err != nil {
			return codexremote.Code("stop_listener_before_setup")
		}
		defer lock.Close()
	}
	dir, err := rulefs.EnsureDir(dir, "F9")
	if err != nil {
		return codexremote.Code("intent_directory_unavailable")
	}
	if command == "--retire-batch" {
		id, err := t.read("Enter the exact batch ID to stop local tracking permanently. No resend or recall.")
		if err != nil {
			return err
		}
		return intent.Retire(dir, id)
	}
	c, err := codexremote.Open(dir)
	if err != nil {
		return err
	}
	defer c.Close()
	switch command {
	case "--remote-status":
		t.print("protocol=3 state=%s liveCheck=false", c.State())
		if b := c.Binding(); b.Host != "" {
			_, policy, err := intent.Policy(dir)
			t.print("host=%s thread=%s policyMatch=%t", b.Host, b.Thread, err == nil && b.Policy == policy)
		}
		t.print("Listener heartbeat: %s", filepath.Join(dir, "status.json"))
		return nil
	case "--setup-remote", "--enroll-remote":
		t.print("Use tools/windows_intent/pc.sh %s on the Harness to request an authorization link.", command[2:])
		return codexremote.Code("remote_harness_required")
	case "--verify-remote-enrollment":
		return c.Verify(ctx)
	case "--check-remote":
		_, policy, err := intent.Policy(dir)
		if err != nil {
			return err
		}
		if policy != c.Binding().Policy {
			return codexremote.Code("remote_binding_required")
		}
		client, err := c.Connect(ctx)
		if err != nil {
			return err
		}
		client.Close()
		t.print("ready transport=remote mode=steer")
		return nil
	case "--remote-hosts", "--pair-remote", "--bind-remote":
		hosts, err := c.Hosts(ctx)
		if err != nil {
			return err
		}
		if command == "--pair-remote" {
			code, err := t.read("Enter the 8-character pairing code from the intended Codex Desktop for https://chatgpt.com. Input is visible.")
			if err != nil {
				return err
			}
			if err = c.Pair(ctx, code); err != nil {
				return err
			}
			hosts, err = c.Hosts(ctx)
			if err != nil {
				return codexremote.Code("remote_pair_unconfirmed")
			}
			t.print("Pair request accepted. Verify the host before binding.")
		}
		for _, h := range hosts {
			t.print("%s online=%t %q", h.Fingerprint, h.Online, h.Name)
		}
		if command != "--bind-remote" {
			return nil
		}
		if err = intent.CanBind(dir); err != nil {
			return err
		}
		profiles, policy, err := intent.Policy(dir)
		if err != nil {
			return err
		}
		for _, p := range profiles {
			t.print("F9 enabled=%t path=%q visualLog=%t maxTags=%d", p.Enabled, p.Path, p.VisualLog, p.OSD.MaxTags)
		}
		host, err := t.read("Enter the selected host fingerprint.")
		if err != nil {
			return err
		}
		thread, err := t.read("Enter the exact thread UUID already open in that Desktop.")
		if err != nil {
			return err
		}
		t.print("Send F9 batch notifications to %s / %s and allow Codex to read the corresponding screenshots and cursor positions.", host, thread)
		confirm, err := t.read("Type BIND to confirm. This does not start the listener.")
		if err != nil || confirm != "BIND" {
			return codexremote.Code("binding_cancelled")
		}
		return c.Bind(ctx, codexremote.Binding{Host: host, Thread: thread, Policy: policy})
	default:
		return codexremote.Code("unknown_command")
	}
}

func reviewBinding(dir string) (string, string, error) {
	if err := intent.CanBind(dir); err != nil {
		return "", "", err
	}
	profiles, policy, err := intent.Policy(dir)
	if err != nil {
		return "", "", err
	}
	var summary strings.Builder
	for _, p := range profiles {
		status, watch := "停用", "關閉"
		if p.Enabled {
			status = "啟用"
		}
		if p.VisualLog {
			watch = "允許後續觀察，可能包含其他視窗"
		}
		fmt.Fprintf(&summary, "%s（%s）\n%s\n畫面觀察　%s\nOSD 最多 %d 個標記\n\n", p.Executable, status, p.Path, watch, p.OSD.MaxTags)
	}
	return policy, summary.String(), nil
}

func manage(dir, command string) int {
	if strings.Contains(command, "=") {
		if codexremote.RunAuthorization(context.Background(), dir, command, codexremote.Open, reviewBinding) != nil {
			return 1
		}
		return 0
	}
	t, err := console()
	if err != nil {
		return 2
	}
	defer windows.CloseHandle(t.in)
	defer windows.CloseHandle(t.out)
	if err = t.manage(context.Background(), dir, command); err != nil {
		t.print("WindowsAgent F9: %s", codexremote.ErrorCode(err))
		return 1
	}
	t.print("WindowsAgent F9: OK")
	return 0
}
