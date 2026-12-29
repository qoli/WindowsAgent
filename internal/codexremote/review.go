package codexremote

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sync/atomic"
	"time"
)

// ReviewPolicy reads the Windows application's policy digest and the text for
// the user. The implementation also rejects a change with work in flight.
type ReviewPolicy func(dir string) (digest, description string, err error)

func (a *authorization) review(ctx context.Context, c *Controller, dir string, policy ReviewPolicy) error {
	return a.reviewWith(ctx, c, dir, policy, a.waitForReview)
}

func (a *authorization) reviewWith(ctx context.Context, c *Controller, dir string, policy ReviewPolicy, ask func(context.Context, formView) (string, error)) error {
	hosts, err := c.Hosts(ctx)
	if err != nil {
		return err
	}
	view := formView{Pair: a.action == "pair-remote", Thread: a.thread, Hosts: hosts}
	var digest string
	if !view.Pair {
		if !slices.ContainsFunc(hosts, func(h Host) bool { return h.Online }) {
			return Code("remote_host_offline")
		}
		if policy == nil || !ValidUUID(view.Thread) {
			return Code("remote_binding_required")
		}
		digest, view.Description, err = policy(dir)
		if err != nil {
			return err
		}
		if len(digest) != 64 || view.Description == "" {
			return Code("invalid_intent_profile")
		}
	}
	value, err := ask(ctx, view)
	if err != nil {
		return err
	}
	if view.Pair {
		if err := c.Pair(ctx, value); err != nil {
			return err
		}
		// A submission alone cannot establish which host was added. Never
		// resend the code after an ambiguous response or a stale host list.
		after, err := c.Hosts(ctx)
		if err != nil {
			return Code("remote_pair_unconfirmed")
		}
		added := 0
		for _, h := range after {
			if !slices.ContainsFunc(hosts, func(old Host) bool { return h.Fingerprint == old.Fingerprint }) {
				added++
			}
		}
		if added != 1 || len(after) != len(hosts)+1 {
			return Code("remote_pair_unconfirmed")
		}
		return nil
	}
	current, _, err := policy(dir)
	if err != nil {
		return err
	}
	if current != digest {
		return Code("remote_binding_changed")
	}
	// Bind rechecks the host, environment and loaded thread before persisting.
	return c.Bind(ctx, Binding{Host: value, Thread: view.Thread, Policy: digest})
}

func (view formView) choice(form url.Values) (string, bool) {
	if view.Pair {
		code := pairingCode(form.Get("pair"))
		return code, len(form) == 1 && code != ""
	}
	host := form.Get("host")
	return host, len(form) == 2 && form.Get("confirm") == "BIND" && slices.ContainsFunc(view.Hosts, func(h Host) bool {
		return h.Online && h.Fingerprint == host
	})
}

// Pairing and binding are distinct operations. No code, host list, prompt or
// user selection is returned through the Harness notification channel.
func (a *authorization) waitForReview(ctx context.Context, view formView) (string, error) {
	ln, err := a.lan.listen()
	if err != nil {
		return "", err
	}
	wait, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	expires, _ := wait.Deadline()
	id := randomToken(16)
	view.Path = "/f9/" + id
	result := make(chan string, 1)
	var used atomic.Bool
	handler := a.lan.form(view, expires, &used, func(w http.ResponseWriter, form url.Values) {
		value, ok := view.choice(form)
		if !ok {
			http.Error(w, "請返回上一頁核對配對碼或綁定選項。", 400)
			return
		}
		if wait.Err() != nil || !used.CompareAndSwap(false, true) {
			http.Error(w, "本次確認已結束。", 410)
			return
		}
		result <- value
		io.WriteString(w, "Windows 已收到。請返回對話查看結果。")
	})
	done, closePage := serveCallback(ln, handler)
	defer closePage()
	if err := a.publish(authNotice{Status: "review_required", ReviewID: id, PastePort: a.lan.port, Expires: expires.Unix()}); err != nil {
		return "", err
	}
	select {
	case <-done:
		return "", Code("remote_lan_page_closed")
	case <-wait.Done():
		return "", Code("remote_authorization_timeout")
	case value := <-result:
		if wait.Err() != nil {
			return "", Code("remote_authorization_timeout")
		}
		return value, nil
	}
}
