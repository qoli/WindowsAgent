package companion

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/netip"
	"strings"

	"github.com/qoli/WindowsAgent/internal/rules"
)

var sharedNetwork = netip.MustParsePrefix("100.64.0.0/10")

func trusted(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || sharedNetwork.Contains(addr)
}

type server struct {
	store *rules.Store
	slots chan struct{}
}

func New(store *rules.Store) http.Handler {
	return &server{store: store, slots: make(chan struct{}, 4)}
}

func healthOK(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"status":"ok"}`)
}

func fail(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": code})
}

func readError(w http.ResponseWriter, err error) {
	if errors.Is(err, fs.ErrNotExist) {
		fail(w, 404, "SKILL_NOT_FOUND")
		return
	}
	fail(w, 503, "SKILL_PUBLICATION_INVALID")
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !trusted(peer.Addr()) {
		fail(w, 403, "COMPANION_LAN_REQUIRED")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		fail(w, 405, "GET_REQUIRED")
		return
	}
	if r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.URL.RawQuery != "" || r.URL.ForceQuery ||
		strings.ContainsAny(r.URL.Path, "\\\x00") || strings.Contains(strings.ToLower(r.URL.EscapedPath()), "%2f") {
		fail(w, 400, "INVALID_SKILL_REQUEST")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/healthz" {
		healthOK(w)
		return
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		fail(w, 503, "COMPANION_BUSY")
		return
	}
	if r.URL.Path == "/v1/skills" {
		catalog, err := Discover(s.store)
		if err != nil {
			readError(w, err)
			return
		}
		json.NewEncoder(w).Encode(catalog)
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/v1/skills/")
	if !ok || !fs.ValidPath(path) || path == "." {
		fail(w, 404, "SKILL_NOT_FOUND")
		return
	}
	id, tail, hasSkill := strings.Cut(path, "/")
	if !hasSkill {
		skills, err := s.store.ReadSkills(id)
		if err != nil {
			readError(w, err)
			return
		}
		json.NewEncoder(w).Encode(Rule{ID: id, Skills: skills})
		return
	}
	name, member, hasMember := strings.Cut(tail, "/")
	if !hasMember {
		name, ok = strings.CutSuffix(name, ".zip")
		if !ok {
			fail(w, 404, "SKILL_NOT_FOUND")
			return
		}
	}
	entry, data, err := s.store.ReadSkill(id, name)
	if err != nil {
		readError(w, err)
		return
	}
	tag := `"` + entry.SHA256 + `"`
	if match := r.Header.Values("If-Match"); len(match) > 0 && (len(match) != 1 || match[0] != tag) {
		fail(w, 412, "SKILL_REVISION_CHANGED")
		return
	}
	w.Header().Set("X-Skill-SHA256", entry.SHA256)
	if !hasMember {
		w.Header().Set("ETag", tag)
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.zip"`)
		w.Write(data)
		return
	}
	// Serve only an exact member from the validated snapshot. Never open a
	// relative path supplied by a client against the live filesystem.
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		readError(w, err)
		return
	}
	var f io.ReadCloser
	for _, item := range archive.File {
		if item.Name == name+"/"+member {
			f, err = item.Open()
			break
		}
	}
	if f == nil && err == nil {
		err = fs.ErrNotExist
	}
	if err != nil {
		readError(w, err)
		return
	}
	defer f.Close()
	if strings.HasSuffix(member, ".md") {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment")
	}
	io.Copy(w, f)
}
