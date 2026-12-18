//go:build windows && amd64 && webatlas

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lxn/win"
	"github.com/qoli/WindowsAgent/Rules/PathOfExileSteam.exe/Tools/navigation/feed"
	"github.com/qoli/WindowsAgent/internal/capture"
	fg "github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/wgc"
	"golang.org/x/sys/windows"
)

type publisher struct {
	endpoint string
	key      []byte
	client   http.Client
}

func (p *publisher) send(f feed.Frame) error {
	body, err := json.Marshal(f)
	if err != nil || len(body) > feed.MaxBody {
		return errors.New("frame size")
	}
	req, err := http.NewRequest(http.MethodPost, p.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Map-Signature", feed.Signature(p.key, body))
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("map receiver HTTP %d", resp.StatusCode)
	}
	return nil
}

func status(s string) feed.Frame {
	return feed.Frame{Version: feed.Version, At: time.Now().UnixMilli(), Status: s}
}

func (p *publisher) run(pid uint32, ttl time.Duration) error {
	deadline := time.Now().Add(ttl)
	if ok, _, _ := windows.NewLazySystemDLL("user32.dll").NewProc("SetProcessDpiAwarenessContext").Call(^uintptr(3)); ok == 0 {
		return errors.New("dpi")
	}
	game, err := fg.Snapshot()
	if err != nil || game.ProcessID != pid || !strings.EqualFold(game.ExecutableName, "PathOfExileSteam.exe") || game.Validate() != nil || !foreground(pid, 2560, 1440) {
		return errors.New("wrong_foreground")
	}
	if win.GetSystemMetrics(0) != 2560 || win.GetSystemMetrics(1) != 1440 {
		return errors.New("viewport")
	}
	identity := fg.IdentityOf(game)
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return errors.New("game_process")
	}
	defer windows.CloseHandle(proc)
	var start, end, kernel, user windows.Filetime
	if windows.GetProcessTimes(proc, &start, &end, &kernel, &user) != nil {
		return errors.New("game_time")
	}
	log := clientLog{path: filepath.Join(filepath.Dir(game.ExecutablePath), "logs", "Client.txt"), pid: pid, started: time.Unix(0, start.Nanoseconds())}
	if err := p.send(status("starting")); err != nil {
		return err
	}
	initCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	device, err := wgc.NewPersistent(initCtx, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		return errors.New("wgc_init")
	}
	defer device.Close()
	request := capture.RegionRequest{Region: capture.ReferenceRegion{X: mapX, Y: mapY, Width: width, Height: height}, Sampling: capture.SamplingReference, MaxPixels: width * height}
	var a atlas
	var from string
	var loadingSince time.Time
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for time.Now().Before(deadline) {
		<-ticker.C
		state, err := windows.WaitForSingleObject(proc, 0)
		if err != nil {
			return errors.New("game_process")
		}
		if state == windows.WAIT_OBJECT_0 {
			return p.send(status("ended"))
		}
		if !foreground(pid, 2560, 1440) {
			a = atlas{}
			from = ""
			if err := p.send(status("paused")); err != nil {
				return err
			}
			continue
		}
		initial := log.info == nil || a.last.IsZero() && loadingSince.IsZero()
		changed, err := log.read()
		if err != nil {
			return errors.New("client_log")
		}
		if changed {
			a = atlas{}
			from = ""
			if !initial {
				loadingSince = time.Now()
				from = log.previous
			}
		}
		ctx, done := context.WithTimeout(context.Background(), 1700*time.Millisecond)
		r, err := device.CaptureRegion(ctx, request)
		done()
		if err != nil {
			return errors.New("wgc_region")
		}
		if !identity.Matches(r.Foreground) || !foreground(pid, 2560, 1440) {
			a = atlas{}
			from = ""
			if err := p.send(status("paused")); err != nil {
				return err
			}
			continue
		}
		if r.FrameWidth != 2560 || r.FrameHeight != 1440 || r.ImageWidth != width || r.ImageHeight != height || len(r.Pixels) != width*height {
			return errors.New("viewport")
		}
		at := r.Foreground.ObservedAt
		if age := time.Since(at); age < 0 || age > 1300*time.Millisecond {
			return errors.New("frame_time")
		}
		pixels := new(crop)
		for i, v := range r.Pixels {
			pixels[i] = rgb{byte(v >> 16), byte(v >> 8), byte(v)}
		}
		prior := a.epoch
		f, err := a.sample(at, pixels)
		if err != nil {
			return errors.New("terrain")
		}
		if prior != 0 && a.epoch != prior && a.segment > 1 || !loadingSince.IsZero() && time.Since(loadingSince) > 30*time.Second {
			from = ""
		}
		if f.Player != nil {
			loadingSince = time.Time{}
		}
		f.Area, f.Level, f.From = log.area, log.level, from
		if err = p.send(f); err != nil {
			return err
		}
	}
	return p.send(status("ended"))
}

func main() {
	if len(os.Args) != 4 {
		return
	}
	id, err := strconv.ParseUint(os.Args[1], 10, 32)
	if err != nil || id == 0 {
		return
	}
	receiver, err := netip.ParseAddrPort(os.Args[2])
	if err != nil || !receiver.Addr().Is4() || !feed.Private(receiver.Addr()) || receiver.Port() < 1024 {
		return
	}
	sec, err := strconv.Atoi(os.Args[3])
	if err != nil || sec < 10 || sec > 86400 {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	key, err := os.ReadFile(exe + ".key")
	if err != nil || len(key) != 32 {
		return
	}
	if os.Remove(exe+".key") != nil {
		return
	}
	pub := publisher{
		endpoint: "http://" + receiver.String() + "/api/feed", key: key,
		client: http.Client{Transport: &http.Transport{MaxConnsPerHost: 1}, Timeout: 3 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	if err := pub.run(uint32(id), time.Duration(sec)*time.Second); err != nil {
		// Keep network diagnostics local. No paths, logs or library errors enter the map.
		code := err.Error()
		if strings.ContainsAny(code, " :/") {
			code = "transport"
		}
		_ = pub.send(status(code))
		_ = os.WriteFile(exe+".error", []byte(code), 0600)
		os.Exit(1)
	}
}
