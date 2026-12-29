package codexremote

import (
	"context"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"
)

// The management goroutine owns the controller. HTTP handlers only see an
// immutable view and a one-use input for that particular step.
type setupStep struct {
	view      formView
	callback  *callback
	answer    chan string
	submitted atomic.Bool
}

type setupPage struct {
	path      string
	current   atomic.Pointer[setupStep]
	displayed chan struct{}
}

func (p *setupPage) show(v formView, cb *callback) *setupStep {
	v.Path, v.Revision = p.path, randomToken(16)
	step := &setupStep{view: v, callback: cb, answer: make(chan string, 1)}
	p.current.Store(step)
	return step
}

func (p *setupPage) prompt(link string, cb *callback) error {
	v := formView{Step: 1, Link: link, Prefix: "http://" + cb.host + callbackPath + "?", Deadline: cb.expires.Local().Format("15:04:05")}
	if cb.scope == stepScope {
		v.Step, v.Enroll = 2, true
	}
	p.show(v, cb)
	return nil
}

func (p *setupPage) ask(ctx context.Context, v formView) (string, error) {
	if v.Step == 0 {
		v.Step = 4
		if v.Pair {
			v.Step = 3
		}
	}
	step := p.show(v, nil)
	select {
	case <-ctx.Done():
		return "", Code("remote_authorization_timeout")
	case answer := <-step.answer:
		if ctx.Err() != nil {
			return "", Code("remote_authorization_timeout")
		}
		return answer, nil
	}
}

func (s *setupStep) busy() bool {
	return s.view.Busy || s.submitted.Load() || (s.callback != nil && s.callback.used.Load())
}

func (p *setupPage) handle(w http.ResponseWriter, fields url.Values) {
	s := p.current.Load()
	v := s.view
	if fields == nil {
		v.Busy = s.busy()
		renderPage(w, v)
		if v.Finished {
			select {
			case p.displayed <- struct{}{}:
			default:
			}
		}
		return
	}
	// A stale tab must not submit data to the next step or replay an input.
	if v.Finished || s.busy() || fields.Get("revision") != v.Revision {
		reloadPage(w, p.path)
		return
	}
	delete(fields, "revision")
	switch {
	case s.callback != nil:
		query, ok := pastedQuery(fields, v.Prefix)
		if !ok || s.callback.consume(query) == http.StatusBadRequest {
			v.Warning = "網址不符。請複製這次跳轉後的完整網址，再貼一次。"
		}
	default:
		answer, ok := v.choice(fields)
		if v.Retry != "" {
			answer, ok = "continue", len(fields) == 1 && fields.Get("next") == "continue"
		}
		if !ok {
			v.Warning = "請核對這一步的輸入後再送出。"
		} else if s.submitted.CompareAndSwap(false, true) {
			s.answer <- answer
		}
	}
	if v.Warning != "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		renderPage(w, v)
		return
	}
	// Turn the form submission into a GET. No callback or pairing code in a URL.
	reloadPage(w, p.path)
}

func reloadPage(w http.ResponseWriter, path string) {
	w.Header().Set("Location", path)
	w.WriteHeader(http.StatusSeeOther)
}

func (a *authorization) connect(ctx context.Context, c *Controller, dir string, policy ReviewPolicy) error {
	ln, err := a.lan.listen()
	if err != nil {
		return err
	}
	wait, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	deadline, _ := wait.Deadline()
	id := randomToken(16)
	p := &setupPage{path: "/f9/" + id, displayed: make(chan struct{}, 1)}
	p.show(formView{Busy: true}, nil)
	done, stop := serveCallback(ln, a.lan.route(p.path, p.handle))
	defer stop()
	go func() {
		select {
		case <-done:
			cancel()
		case <-wait.Done():
		}
	}()
	if err := a.publish(authNotice{Status: "review_required", ReviewID: id, PastePort: a.lan.port, Expires: deadline.Unix()}); err != nil {
		return err
	}
	c.notify = p.prompt
	defer func() { c.notify = nil }()
	err = p.run(wait, c, dir, a.thread, policy)
	result := formView{Finished: true}
	if err != nil {
		result.Failure = ErrorCode(err)
	}
	p.show(result, nil)
	// Keep the result available for a browser following the last POST.
	select {
	case <-p.displayed:
	case <-time.After(15 * time.Second):
	case <-wait.Done():
	}
	return err
}

func (p *setupPage) run(ctx context.Context, c *Controller, dir, thread string, policy ReviewPolicy) error {
	for c.State() != "enrolled" {
		var err error
		step := 1
		switch c.State() {
		case "profile_missing":
			err = c.Setup(ctx)
		case "login":
			step = 2
			err = c.Enroll(ctx)
		case "pending":
			err = c.Verify(ctx)
		default:
			return Code("invalid_remote_profile")
		}
		if err == Code("remote_authorization_timeout") && ctx.Err() == nil {
			// Only a pre-exchange expiry can be restarted from this view.
			_, err = p.ask(ctx, formView{Step: step, Retry: "授權連結已過期。請在準備好時取得新連結。"})
		}
		if err != nil {
			return err
		}
	}
	hosts, err := c.Hosts(ctx)
	if err != nil {
		return err
	}
	if len(hosts) == 0 {
		a := authorization{action: "pair-remote"}
		if err := a.reviewWith(ctx, c, dir, policy, p.ask); err != nil {
			return err
		}
	}
	a := authorization{action: "bind-remote", thread: thread}
	return a.reviewWith(ctx, c, dir, policy, p.ask)
}
