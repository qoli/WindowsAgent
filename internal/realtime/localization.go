package realtime

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/locator"
)

type Detector interface {
	Detect(context.Context, *evidencereader.Sample, locator.Request) (locator.Result, error)
}

// Explicit lists are exact. Only direct turns can provide a point themselves.
func (m Mode) Locators(tools locator.Tools) (locator.Tools, error) {
	if err := tools.Validate(); err != nil {
		return nil, err
	}
	if m == Direct && tools == nil {
		return append(locator.Tools{locator.Point}, tools.Effective()...), nil
	}
	if m != Direct && slices.Contains(tools, locator.Point) {
		return nil, errors.New("point requires direct mode")
	}
	return tools.Effective(), nil
}

// SetLocators binds the immutable selection before standalone replay begins.
// Run manages detector lifetime for live episodes.
func (s *Session) SetLocators(tools locator.Tools, d Detector) error {
	if s.turns != 0 {
		return ErrPending
	}
	selected, err := s.mode.Locators(tools)
	if err != nil {
		return err
	}
	s.locators = selected
	s.detector = d
	return nil
}

type Localization struct {
	Request   locator.Request `json:"request"`
	Result    *locator.Result `json:"result,omitempty"`
	Point     *Point          `json:"point,omitempty"`
	Failure   string          `json:"failure,omitempty"`
	ElapsedMS float64         `json:"elapsedMs"`
}

func requests(tools locator.Tools, d Decision) ([]locator.Request, error) {
	if !d.Op.Pointer() {
		return nil, nil
	}
	targets := []string{d.Target}
	if d.Op == Drag {
		targets = append(targets, d.Destination)
	}
	var out []locator.Request
	for _, s := range targets {
		r, err := tools.Parse(s)
		if err != nil {
			return nil, err
		}
		if coordinateTarget.MatchString(r.Target) || coordinateTarget.MatchString(r.Object) {
			return nil, ErrPoint
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Session) localize(ctx context.Context, t *Turn, r locator.Request, ask func(Stage, string) (string, error)) (point Point, err error) {
	index := len(t.Locations)
	if s.journal != nil {
		if err := s.journal.appendEvent("locator.start", map[string]any{
			"id": t.ID, "index": index, "op": t.Op, "request": r,
		}, false); err != nil {
			return Point{}, err
		}
	}
	started := time.Now()
	trace := Localization{Request: r}
	defer func() {
		trace.ElapsedMS = milliseconds(started)
		if err != nil {
			trace.Failure = err.Error()
		} else {
			trace.Point = &point
		}
		t.Locations = append(t.Locations, trace)
		if s.journal != nil {
			if logErr := s.journal.Record("locator.result", map[string]any{
				"id": t.ID, "index": index, "location": trace,
			}); logErr != nil {
				err = logErr
			}
		}
	}()
	p := t.Sample
	if r.Tool == locator.Point {
		return Point{nativeAxis(*r.X, p.Width), nativeAxis(*r.Y, p.Height)}, nil
	}
	if r.Tool == locator.VLM {
		coords, e := ask(Locate, s.task.locatePrompt(r.Target))
		if e != nil {
			return Point{}, e
		}
		return parseLocatePoint(coords, p.Width, p.Height)
	}
	if s.detector == nil {
		return Point{}, errors.New("LOCATE_DETECTOR_UNAVAILABLE")
	}
	result, e := s.detector.Detect(ctx, p, r)
	if e != nil {
		return Point{}, e
	}
	trace.Result = &result
	x, y, e := r.Resolve(&result, p.Width, p.Height)
	return Point{x, y}, e
}
