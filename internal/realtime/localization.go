package realtime

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/locator"
)

type Detector interface {
	Detect(context.Context, *evidencereader.Sample, locator.Request) (locator.Result, error)
}

// SetLocators binds the immutable selection before standalone replay begins.
// Run manages detector lifetime for live episodes.
func (s *Session) SetLocators(tools locator.Tools, d Detector) error {
	if s.turns != 0 {
		return ErrPending
	}
	if err := tools.Validate(); err != nil {
		return err
	}
	s.locators = tools.Effective()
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
	}()
	p := t.Sample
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
	x, y, e := r.Center(result, p.Width, p.Height)
	return Point{x, y}, e
}

// Decide owns tool selection. Only detector-specific arguments remain to infer.
func (d Decision) locatorRequests(task Task, ask func(string) (string, error)) ([]locator.Request, error) {
	endpoints := []Endpoint{{Tool: d.TargetTool, Description: d.Target}}
	if d.Op == Drag {
		endpoints = append(endpoints, Endpoint{Tool: d.DestinationTool, Description: d.Destination})
	}
	out := make([]locator.Request, 0, len(endpoints))
	for _, e := range endpoints {
		if e.Tool == locator.VLM {
			out = append(out, locator.Request{Tool: e.Tool, Target: e.Description})
			continue
		}
		reply, err := ask(task.detectorPrompt(e))
		if err != nil {
			return nil, err
		}
		r, err := (locator.Tools{e.Tool}).Parse(reply)
		if err != nil {
			return nil, err
		}
		if coordinateTarget.MatchString(r.Object) {
			return nil, ErrPoint
		}
		out = append(out, r)
	}
	return out, nil
}

func (t Task) detectorPrompt(e Endpoint) string {
	p := "Prepare the arguments for " + e.Tool + ". Return only one JSON object, without Markdown or coordinates." + locator.Tools{e.Tool}.ArgumentPolicy()
	if t.LocatePrompt != "" {
		p += "\nLocation guidance:\n" + t.LocatePrompt
	}
	return p + "\nTarget: " + strconv.Quote(e.Description)
}
