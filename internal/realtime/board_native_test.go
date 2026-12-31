//go:build boardreplay

package realtime

import (
	"context"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/qwen4"
	"github.com/qoli/WindowsAgent/internal/videocapture"
	"image"
	"os"
	"strings"
	"testing"
	"time"
)

func metalReplay(t *testing.T, c boardCase) (context.Context, *qwen4.Stream) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	t.Cleanup(cancel)
	plan, err := qwen4.Inspect(qwen4.Config{ModelDir: os.Getenv("QWEN4_TEST_MODEL"), VisionExecutable: os.Getenv("QWEN4_TEST_VISION"), StrataProfile: os.Getenv("QWEN4_TEST_PROFILE"), Width: 960, Height: 544})
	if err != nil {
		t.Fatal(err)
	}
	n, err := plan.StartWithCells(ctx, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.Close)
	var frames []*evidencereader.Sample
	for _, f := range c.Frames {
		tr := replayTurn(c.Board, f)
		tr.Sample.PixelFormat = videocapture.PixelFormatBGRX32BottomUp
		tr.Sample.SHA256 = f.SHA
		frames = append(frames, tr.Sample)
	}
	stream, err := n.BoardReplay(frames)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stream.Close() })
	return ctx, stream
}
func TestBoardMetal(t *testing.T) {
	c := replayCase(t)
	ctx, stream := metalReplay(t, c)
	s := Session{task: Task{Board: &c.Board}}
	for _, f := range c.Frames {
		p, err := stream.Begin(ctx, 0)
		if err != nil {
			t.Fatal(err)
		}
		tr := replayTurn(c.Board, f)
		tr.Sample = p
		ask := func(stage Stage, prompt string, r *image.Rectangle) (string, error) {
			res, e := stream.AskCell(ctx, *r, prompt, s.outputLimit(stage))
			if e != nil {
				return "", e
			}
			t.Log(f.Sequence, r, res.Answer.Text, res.ElapsedMS)
			tr.Branches = append(tr.Branches, Inference{Answer: *res.Answer})
			return res.Answer.Text, nil
		}
		if err = s.scanBoard(&tr, ask, func(Stage) error { return nil }); err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, v := range tr.Grid.Cells {
			got += v.Label
		}
		t.Log(f.Sequence, tr.Board.Counts)
		if got != f.Expected || strings.Join(tr.Board.Rows, "") != f.Expected || tr.Board.Frame.Sequence != f.Sequence {
			t.Errorf("sequence %d got %s want %s", f.Sequence, got, f.Expected)
		}
		if _, err = stream.Ask(ctx, "Read the title only.", 64); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBoardMetalChoice(t *testing.T) {
	c := replayCase(t)
	ctx, stream := metalReplay(t, c)
	s, err := NewSession(Task{Goal: "Sort the left board into the target layout without moving protected objects.", Guide: "Is the left grid unobstructed? Answer yes or no.\nInspect the left board with BOARD. Transfer one misplaced item to a matching empty slot. Never swap.", Condition: "All cells match.", Board: &c.Board}, stream)
	if err != nil {
		t.Fatal(err)
	}
	s.scope = DesktopScope()
	tr, err := s.Next(ctx, allowBoundary)
	for _, branch := range tr.Branches {
		t.Log(branch.Stage, branch.Answer.Text)
	}
	if err != nil || tr.Board == nil || !acceptsPair(tr.Board.Choices, tr.Decision) {
		t.Fatal(err, tr.Decision)
	}
	t.Log(tr.Target, tr.Destination, tr.Point, tr.To)
}
