package codexremote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/qoli/WindowsAgent/internal/rulefs"
)

// One short-lived setup exchange. No grant, verifier, device key, account
// identifier or callback URL goes into a notice or a command argument.
type authNotice struct {
	ID        string `json:"id"`
	Action    string `json:"action"`
	Status    string `json:"status"`
	URL       string `json:"authorizationUrl,omitempty"`
	PastePort int    `json:"pastePort,omitempty"`
	ReviewID  string `json:"reviewId,omitempty"`
	Expires   int64  `json:"expiresAt,omitempty"`
	State     string `json:"controller,omitempty"`
	Error     string `json:"error,omitempty"`
}

type authorization struct {
	path, id, action string
	lan              *lanPage
	thread           string
}

func parseAuthorization(dir, command string) (*authorization, error) {
	op, args, _ := strings.Cut(command, "=")
	id, target, lan := strings.Cut(args, ",")
	if !validHost(id) {
		return nil, Code("invalid_remote_authorization_request")
	}
	a := &authorization{path: filepath.Join(dir, "auth-"+id), id: id}
	switch op {
	case "--setup-remote", "--enroll-remote":
	case "--check-remote":
		if !ValidUUID(target) {
			return nil, Code("invalid_remote_authorization_request")
		}
		a.thread, lan = target, false
	case "--pair-remote", "--bind-remote", "--connect-remote":
		if !lan {
			return nil, Code("invalid_remote_authorization_request")
		}
		if op == "--bind-remote" || op == "--connect-remote" {
			a.thread, target, _ = strings.Cut(target, ",")
			if !ValidUUID(a.thread) {
				return nil, Code("invalid_remote_authorization_request")
			}
		}
	default:
		return nil, Code("invalid_remote_authorization_request")
	}
	a.action = op[2:]
	if lan {
		var err error
		a.lan, err = parseLANPage(target)
		if err != nil {
			return nil, err
		}
	}
	return a, nil
}

func (a *authorization) publish(n authNotice) error {
	n.ID, n.Action = a.id, a.action
	if rulefs.WriteJSON(a.path+".json", n) != nil {
		return Code("remote_notification_failed")
	}
	return nil
}

func (a *authorization) notify(link string, cb *callback) error {
	n := authNotice{Status: "authorization_required", URL: link, Expires: cb.expires.Unix()}
	if a.lan != nil {
		n.PastePort = a.lan.port
	}
	return a.publish(n)
}

func (a *authorization) run(ctx context.Context, c *Controller) error {
	c.notify, c.lan = a.notify, a.lan
	defer func() { c.notify, c.lan = nil, nil }()
	if a.action == "setup-remote" {
		return c.Setup(ctx)
	}
	return c.Enroll(ctx)
}

// RunAuthorization is the Windows management entry point. The Harness reads
// only the notice for its own invocation, over the pinned PC file service.
func RunAuthorization(ctx context.Context, dir, command string, open func(string) (*Controller, error), policy ReviewPolicy) (err error) {
	root, err := rulefs.EnsureDir(dir, "F9")
	if err != nil {
		return Code("intent_directory_unavailable")
	}
	a, err := parseAuthorization(root, command)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(a.path + ".json"); !errors.Is(err, os.ErrNotExist) {
		return Code("remote_authorization_conflict")
	}
	if err = a.publish(authNotice{Status: "starting"}); err != nil {
		return err
	}
	var c *Controller
	defer func() {
		n := authNotice{Status: "completed"}
		if c != nil {
			n.State = c.State()
		}
		if err != nil {
			n.Status = "failed"
			n.Error = ErrorCode(err)
		}
		if e := a.publish(n); e != nil {
			_ = os.Remove(a.path + ".json")
			err = e
		}
	}()
	lock, err := rulefs.Lock(dir, "instance.lock", true, false)
	if err != nil {
		return Code("stop_listener_before_setup")
	}
	defer lock.Close()
	c, err = open(root)
	if err != nil {
		return err
	}
	defer c.Close()
	if a.action == "check-remote" {
		if policy == nil || c.Binding().Thread != a.thread {
			return Code("remote_binding_required")
		}
		digest, _, err := policy(root)
		if err != nil {
			return err
		}
		if digest != c.Binding().Policy {
			return Code("remote_binding_changed")
		}
		client, err := c.Connect(ctx)
		if err != nil {
			return err
		}
		client.Close()
		return nil
	}
	if a.action == "connect-remote" {
		return a.connect(ctx, c, root, policy)
	}
	if a.action == "pair-remote" || a.action == "bind-remote" {
		return a.review(ctx, c, root, policy)
	}
	return a.run(ctx, c)
}
