// Command windows-gamepad is an opt-in local Xbox controller for a Windows x64 login.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/qoli/WindowsAgent/internal/gamepad"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	r, e := execute(ctx, os.Args[1:])
	cancel()
	if e != nil {
		r = gamepad.Result{Version: gamepad.Version, Code: "GAMEPAD_ERROR", Error: e.Error()}
	}
	if r.Version != "" {
		json.NewEncoder(os.Stdout).Encode(r)
	}
	if e != nil || r.Version != "" && !r.OK {
		os.Exit(1)
	}
}

func execute(ctx context.Context, args []string) (gamepad.Result, error) {
	var empty gamepad.Result
	if len(args) == 0 {
		return empty, errors.New("expected serve, status, press, neutral or stop")
	}
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	f.SetOutput(io.Discard)
	q := gamepad.Request{Op: args[0]}
	var pid uint64
	var names, dll, hash string
	var ttl time.Duration
	var lx, ly, rx, ry, lt, rt int
	f.BoolVar(&q.Private, "private", false, "select or require the private pipe backend")
	switch q.Op {
	case "serve":
		f.StringVar(&dll, "dll", "", "absolute ViGEmClient.dll")
		f.StringVar(&hash, "sha256", "", "expected DLL hash")
		f.DurationVar(&ttl, "ttl", 30*time.Minute, "maximum connected time")
	case "press":
		f.Uint64Var(&pid, "pid", 0, "expected foreground PID")
		f.StringVar(&names, "buttons", "", "comma separated buttons")
		f.IntVar(&q.MS, "ms", 120, "hold 30..2000 milliseconds")
		f.IntVar(&lx, "lx", 0, "left stick X")
		f.IntVar(&ly, "ly", 0, "left stick Y")
		f.IntVar(&rx, "rx", 0, "right stick X")
		f.IntVar(&ry, "ry", 0, "right stick Y")
		f.IntVar(&lt, "lt", 0, "left trigger")
		f.IntVar(&rt, "rt", 0, "right trigger")
	case "neutral", "status", "stop":
	default:
		return empty, fmt.Errorf("unknown command %q", q.Op)
	}
	if e := f.Parse(args[1:]); e != nil {
		return empty, e
	}
	if f.NArg() != 0 {
		return empty, errors.New("unexpected positional arguments")
	}
	if q.Op == "serve" {
		return empty, gamepad.Serve(ctx, dll, hash, ttl, q.Private)
	}
	if q.Op == "press" {
		if pid == 0 || pid > 0xffffffff {
			return empty, errors.New("positive --pid required")
		}
		for _, a := range []int{lx, ly, rx, ry} {
			if a < -32768 || a > 32767 {
				return empty, errors.New("stick out of range")
			}
		}
		if lt < 0 || rt < 0 || lt > 255 || rt > 255 {
			return empty, errors.New("trigger out of range")
		}
		m, e := gamepad.Buttons(names)
		if e != nil {
			return empty, e
		}
		q.Report = gamepad.Report{Buttons: m, LX: int16(lx), LY: int16(ly), RX: int16(rx), RY: int16(ry), LT: uint8(lt), RT: uint8(rt)}
	}
	return gamepad.Invoke(ctx, q, uint32(pid))
}
