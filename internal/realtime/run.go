package realtime

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/qwen4"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

const Protocol = "windowsagent-realtime-episode-v1"

// InferencePlan is resolved once by the trusted launcher, never by an episode.
type InferencePlan = qwen4.EnginePlan

// Runtime binds an existing recorder run to a private inference plan,
// which may select different workers per tool. The Harness gets no owner credentials.
type Runtime struct {
	EpisodePath    string
	Plan           InferencePlan
	Peer           *evidencereader.Peer
	ReuseIdentical bool
	RunID          string
	FPS            int
	Origin         string
	Listening      func()
	Stderr         io.Writer
}

func OutputLimit(p InferencePlan) int {
	if n := p.Identity().MaxOutputTokens; n > 0 {
		return n
	}
	return MaxTokens
}

func fixedScope(s Scope) Scope {
	s.Operations = slices.Clone(s.Operations)
	s.ModifiedClicks = slices.Clone(s.ModifiedClicks)
	for i := range s.ModifiedClicks {
		s.ModifiedClicks[i].Keys = slices.Clone(s.ModifiedClicks[i].Keys)
	}
	if s.Keyboard != nil {
		s.Keyboard = s.Keyboard.clone()
	}
	if s.Region != nil {
		r := *s.Region
		s.Region = &r
	}
	if s.Motion != nil {
		m := *s.Motion
		s.Motion = &m
	}
	return s
}

// Run owns a bounded live episode, including cold startup,
// lease release and worker shutdown. The caller owns the private journal.
func Run(ctx context.Context, cfg Config, rt Runtime, j *Journal) (Assessment, error) {
	var a Assessment
	if err := cfg.Validate(); err != nil {
		return a, err
	}
	if rt.Plan == nil || rt.Peer == nil || rt.RunID == "" || !videocapture.ValidFPS(rt.FPS) || j == nil {
		return a, ErrTask
	}
	if cfg.Limits.MaxAgeMS == 0 {
		cfg.Limits.MaxAgeMS = 5000
	} // Largest age supported by Evidence.
	cfg.Scope = fixedScope(cfg.Scope)
	start := time.Now()
	if cfg.Limits.Seconds > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(cfg.Limits.Seconds)*time.Second)
		defer cancel()
	}
	ctx, stop := j.Watch(ctx)
	defer stop()
	err := execute(ctx, cfg, rt, j, &a)
	if cause := context.Cause(ctx); cause != nil && !errors.Is(err, cause) {
		err = errors.Join(err, cause)
	}
	a.ElapsedMS = milliseconds(start)
	if err == nil {
		err = j.checkStop()
	}
	if err != nil {
		a.End = "halt"
		a.Error = err.Error()
		// Attach requests can fail outside the feed pump.
		var failure *evidencereader.ServerError
		if a.Feed.DiagnosticID == "" && errors.As(err, &failure) {
			a.Feed.DiagnosticID = failure.DiagnosticID
		}
	}
	a.Accepted = false // Only the Harness assesses the goal after exit.
	if save := j.document("assessment.json", a); save != nil {
		a.Accepted = false
		return a, errors.Join(err, save)
	}
	return a, err
}

func execute(ctx context.Context, cfg Config, rt Runtime, j *Journal, a *Assessment) (retErr error) {
	var w *Windows
	var err error
	if cfg.Limits.Actions > 0 {
		w, err = NewWindows(rt.Origin, j.Record)
		if err != nil {
			return err
		}
		defer w.Close()
	}
	manifest := map[string]any{"protocol": Protocol, "toolProtocol": ToolProtocol, "runtime": rt.Plan.Identity(), "runId": rt.RunID, "fps": rt.FPS, "reuseIdentical": rt.ReuseIdentical, "configuration": cfg, "start": time.Now().UTC(), "guideSha256": fmt.Sprintf("%x", sha256.Sum256([]byte(cfg.Task.Guide)))}
	// Configuration is the immutable snapshot. Never reopen the source on replay.
	manifest["journalId"] = j.ID()
	manifest["episodePath"] = rt.EpisodePath
	manifest["traceVersion"] = 2
	limit := OutputLimit(rt.Plan)
	manifest["maxTokens"] = limit
	tools := ToolIdentities(rt.Plan)
	if tools != nil {
		manifest["tools"] = tools
	}
	if err = j.document("manifest.json", manifest); err != nil {
		return err
	}
	if err = j.checkStop(); err != nil {
		return err
	}
	begin := time.Now()
	engine, err := rt.Plan.StartEngine(ctx, rt.Stderr)
	if err != nil {
		return err
	}
	defer engine.Close()
	a.StartupMS = milliseconds(begin)
	if err = j.Record("ready", map[string]any{"startupMs": a.StartupMS}); err != nil {
		return err
	}
	r, err := rt.Peer.Attach(ctx, rt.RunID, rt.FPS, rt.Listening)
	if err != nil {
		return err
	}
	defer func() {
		end, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := r.Close(end); err != nil {
			retErr = errors.Join(retErr, err)
			return
		}
		if err := j.Record("detached", r.Lease().ReaderID); err != nil {
			retErr = errors.Join(retErr, err)
		}
	}()
	if err = j.Record("attached", r.Lease()); err != nil {
		return err
	}
	validate := func(ctx context.Context, h evidencepull.Header) error {
		return j.Record("bound", h)
	}
	pull := evidencereader.Options{Fresh: true, WaitMS: 200, MaxAgeMS: cfg.Limits.MaxAgeMS}
	live, err := engine.OpenStream(ctx, r, qwen4.StreamOptions{Pull: pull, ReuseIdentical: rt.ReuseIdentical}, validate)
	if err != nil {
		return err
	}
	defer func() {
		if err := live.Close(); err != nil && !errors.Is(retErr, err) {
			retErr = errors.Join(retErr, err)
		}
		a.Feed = live.Stats()
	}()
	session, err := NewSession(cfg.Task, live)
	if err != nil {
		return err
	}
	session.maxTokens = limit
	session.tools = tools
	e := episode{config: cfg, session: session, stream: live, host: w, log: j, result: a}
	return e.run(ctx)
}
