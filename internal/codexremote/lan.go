package codexremote

import (
	_ "embed"
	"html/template"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// An optional, per-invocation page for the operator's trusted LAN. Both the
// exact interface to bind and the name the user opens come from the Harness.
// The LAN address is never sent to the OAuth provider.
type lanPage struct {
	host string
	addr netip.Addr
	port int
}

var lanLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var overlay = netip.MustParsePrefix("100.64.0.0/10")

func privateAddress(ip netip.Addr) bool {
	return ip.Zone() == "" && (ip.IsPrivate() || overlay.Contains(ip))
}

func parseLANPage(target string) (*lanPage, error) {
	const invalid = Code("invalid_remote_lan_address")
	name, address, _ := strings.Cut(target, ",")
	ip, err := netip.ParseAddr(address)
	if err != nil || !privateAddress(ip) || ip.Is4In6() || len(name) > 253 {
		return nil, invalid
	}
	if literal, err := netip.ParseAddr(name); err == nil {
		if literal != ip {
			return nil, invalid
		}
	} else {
		for _, label := range strings.Split(name, ".") {
			if !lanLabel.MatchString(label) {
				return nil, invalid
			}
		}
	}
	return &lanPage{host: name, addr: ip}, nil
}

func (p *lanPage) listen() (net.Listener, error) {
	ln, err := net.ListenTCP("tcp", net.TCPAddrFromAddrPort(netip.AddrPortFrom(p.addr, 0)))
	if err != nil {
		return nil, Code("remote_lan_page_unavailable")
	}
	p.port = ln.Addr().(*net.TCPAddr).Port
	return ln, nil
}

//go:embed lan.html
var pageHTML string

var returnPage = template.Must(template.New("return").Parse(pageHTML))

func (p *lanPage) handler(cb *callback) http.Handler {
	prefix := "http://" + cb.host + callbackPath + "?"
	view := formView{Path: "/f9", Enroll: cb.scope == stepScope, Prefix: prefix}
	return p.form(view, cb.expires, &cb.used, func(w http.ResponseWriter, form url.Values) {
		query, ok := pastedQuery(form, prefix)
		if !ok {
			http.Error(w, "回呼地址不符。請返回上一頁，貼上這次跳轉後的完整網址。", 400)
			return
		}
		cb.accept(w, query)
	})
}

// Treat the address only as data. Never navigate to it or forward it.
func pastedQuery(form url.Values, prefix string) (string, bool) {
	query, ok := strings.CutPrefix(strings.TrimSpace(form.Get("response")), prefix)
	return query, len(form) == 1 && ok && !strings.ContainsAny(query, "#\r\n\t")
}

type formView struct {
	Path, Prefix            string
	Enroll                  bool
	Pair                    bool
	Thread, Description     string
	Hosts                   []Host
	Step                    int
	Revision, Link          string
	Deadline                string
	Busy, Finished          bool
	Retry, Failure, Warning string
}

func (p *lanPage) form(view formView, expires time.Time, used *atomic.Bool, submit func(http.ResponseWriter, url.Values)) http.Handler {
	return p.route(view.Path, func(w http.ResponseWriter, form url.Values) {
		if !time.Now().Before(expires) || used.Load() {
			http.Error(w, "本次授權已結束。請返回對話查看結果。", 410)
			return
		}
		if form == nil {
			renderPage(w, view)
			return
		}
		submit(w, form)
	})
}

func renderPage(w http.ResponseWriter, view formView) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = returnPage.Execute(w, view)
}

func (p *lanPage) route(path string, handle func(http.ResponseWriter, url.Values)) http.Handler {
	host := net.JoinHostPort(p.host, strconv.Itoa(p.port))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !(privateAddress(peer.Addr()) || peer.Addr().IsLoopback()) ||
			!strings.EqualFold(r.Host, host) || r.RequestURI != path {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet:
			handle(w, nil)
		case http.MethodPost:
			if r.Header.Get("Origin") != "http://"+host {
				http.Error(w, "請從本次 Windows 授權頁送出。", 403)
				return
			}
			media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || media != "application/x-www-form-urlencoded" {
				http.Error(w, "表單格式錯誤。", 415)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 100<<10)
			if r.ParseForm() != nil || len(r.PostForm) == 0 {
				http.Error(w, "表單不完整。", 400)
				return
			}
			for _, values := range r.PostForm {
				if len(values) != 1 {
					http.Error(w, "重複的表單欄位。", 400)
					return
				}
			}
			handle(w, r.PostForm)
		default:
			h.Set("Allow", "GET, POST")
			http.Error(w, "只接受開頁與提交。", 405)
		}
	})
}
