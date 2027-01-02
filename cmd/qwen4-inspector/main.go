// Command qwen4-inspector follows active runners and replays private journals.
// It never connects to Windows. Locator tests run locally on recorded frames.
package main

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/qoli/WindowsAgent/internal/journalstore"
)

//go:embed index.html inspector.js reference.js timing.js trace.js lab.js style.css
var ui embed.FS

type episode struct {
	Journal    *journalstore.Metadata `json:"journal,omitempty"`
	Incomplete bool                   `json:"incomplete,omitempty"`
	Missing    bool                   `json:"missing,omitempty"`
	Name       string                 `json:"name"`
	Manifest   json.RawMessage        `json:"manifest"`
	Verified   bool                   `json:"verified"`
	dir        string
	start      time.Time
}

func load(dir string) (episode, error) { return readEpisode(dir, true) }

func indexEpisode(dir string) (episode, error) { return readEpisode(dir, false) }

func readEpisode(dir string, detail bool) (episode, error) {
	var e episode
	path, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return e, err
	}
	e.dir = path
	e.Name = filepath.Base(path)
	if e.Name == "episode" || e.Name == "go" {
		e.Name = filepath.Base(filepath.Dir(path))
	}
	if meta, readErr := e.read("journal.json"); readErr == nil {
		var m journalstore.Metadata
		if json.Unmarshal(meta, &m) == nil && m.Valid(path) {
			e.Journal = &m
			e.Name = m.Name
			e.start = m.Created
		}
	} else if !os.IsNotExist(readErr) {
		return e, readErr
	}
	// Keep only the start time in the index. Journal identity and creation
	// time are available even before the runner writes a manifest.
	if !detail && e.Journal != nil {
		f, err := e.open("manifest.json")
		if os.IsNotExist(err) {
			e.Incomplete = true
			return e, nil
		}
		if err != nil {
			return e, err
		}
		defer f.Close()
		var header struct{ Start time.Time }
		if json.NewDecoder(io.LimitReader(f, 2<<20)).Decode(&header) == nil && !header.Start.IsZero() {
			e.start = header.Start
		}
		return e, nil
	}
	b, err := e.read("manifest.json")
	if os.IsNotExist(err) && e.Journal != nil {
		e.Incomplete = true
		return e, nil
	}
	if err != nil {
		return e, err
	}
	var m struct {
		Protocol, GuideSHA256 string
		Start                 time.Time
		Configuration         struct{ Task struct{ Guide string } }
	}
	if json.Unmarshal(b, &m) != nil || m.Protocol != "windowsagent-realtime-episode-v1" || m.Configuration.Task.Guide == "" {
		return e, fmt.Errorf("invalid episode %s", dir)
	}
	e.start = m.Start
	if detail {
		e.Manifest = b
	}
	e.Verified = fmt.Sprintf("%x", sha256.Sum256([]byte(m.Configuration.Task.Guide))) == m.GuideSHA256
	return e, nil
}

func (e episode) open(name string) (*os.File, error) {
	path := filepath.Join(e.dir, name)
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if resolved != path {
		return nil, os.ErrPermission
	}
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, os.ErrPermission
	}
	return os.Open(path)
}
func (e episode) read(name string) ([]byte, error) {
	f, err := e.open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 2<<20))
}

// Follow complete lines only. A terminal assessment is atomic and is written
// after all events, so check for it before draining the next batch.
func (e episode) stream(w http.ResponseWriter, r *http.Request) {
	f, err := e.open("events.jsonl")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "text/event-stream")
	flush := w.(http.Flusher)
	fmt.Fprint(w, ": connected\n\n")
	flush.Flush()
	reader := bufio.NewReader(f)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var pending []byte
	fail := func() { fmt.Fprint(w, "event: broken\ndata: invalid journal\n\n") }
	for {
		closed := false
		if e.Journal != nil {
			var meta journalstore.Metadata
			data, err := e.read("journal.json")
			if err != nil || json.Unmarshal(data, &meta) != nil || meta.ID != e.Journal.ID {
				fail()
				return
			}
			closed = meta.Closed != nil
		}
		result, err := e.read("assessment.json")
		if err != nil && !os.IsNotExist(err) {
			fail()
			return
		}
		for {
			line, readErr := reader.ReadBytes('\n')
			pending = append(pending, line...)
			if readErr == io.EOF {
				break
			}
			if readErr != nil || !json.Valid(pending) {
				fail()
				return
			}
			if _, err := fmt.Fprintf(w, "data: %s\n", pending); err != nil {
				return
			}
			pending = nil
		}
		if result != nil {
			if len(pending) > 0 || !json.Valid(result) {
				fail()
				return
			}
			compact, _ := json.Marshal(json.RawMessage(result))
			fmt.Fprintf(w, "event: assessment\ndata: %s\n\n", compact)
			return
		}
		if closed {
			if len(pending) > 0 {
				fail()
				return
			}
			fmt.Fprint(w, "event: closed\ndata: {}\n\n")
			return
		}
		fmt.Fprint(w, "event: caughtup\ndata: {}\n\n")
		flush.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}

var digest = regexp.MustCompile("^[0-9a-f]{64}$")

func (lib *library) handler(host, base string) http.Handler {
	mux := http.NewServeMux()
	lab := &locatorLab{library: lib}
	lab.workers.Root = lib.locatorRoot
	mux.HandleFunc("GET /locator-test", lab.serve)
	mux.HandleFunc("POST /locator-test", lab.serve)
	mux.HandleFunc("GET /live", lib.live)
	mux.HandleFunc("GET /catalog", lib.catalog)
	mux.HandleFunc("GET /history", lib.catalog)
	mux.HandleFunc("GET /episode/{id}/{item}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		i, err := strconv.Atoi(id)
		lib.Lock()
		if err != nil {
			lib.ensureIndex()
			var ok bool
			if i, ok = lib.byKey[id]; ok {
				err = nil
			}
		}
		if err != nil || i < 0 || i >= len(lib.items) || lib.items[i].Missing {
			lib.Unlock()
			http.NotFound(w, r)
			return
		}
		e := lib.items[i]
		lib.Unlock()
		item := r.PathValue("item")
		if item == "detail" {
			full, err := load(e.dir)
			if err != nil || full.key() != e.key() {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(full)
			return
		}
		if item == "events" {
			e.stream(w, r)
			return
		}
		name := "proof.png"
		if item != "proof" {
			if !digest.MatchString(item) {
				http.NotFound(w, r)
				return
			}
			name = filepath.Join("pixels", item+".png")
		}
		f, err := e.open(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "image/png")
		io.Copy(w, f)
	})
	mux.Handle("GET /", http.FileServerFS(ui))
	guarded := http.StripPrefix(base, mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expected := host
		if addr, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok {
			// A wildcard listener accepts the concrete destination IP and port.
			expected = addr.String()
		}
		if r.Host != expected || r.Header.Get("Sec-Fetch-Site") == "cross-site" && r.Header.Get("Sec-Fetch-Mode") != "navigate" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		guarded.ServeHTTP(w, r)
	})
}

// A login-launched viewer must retain its URL across restarts. The key
// stays out of argv and launcher logs. Interactive launches remain ephemeral.
type serviceConfig struct {
	Port     int
	Key      string
	Episodes []string
}

func readService(path string) (serviceConfig, error) {
	var cfg serviceConfig
	st, err := os.Lstat(path)
	if err != nil {
		return cfg, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
		return cfg, fmt.Errorf("service config must be an owner-only regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	if json.Unmarshal(data, &cfg) != nil || cfg.Port < 1 || cfg.Port > 65535 || !regexp.MustCompile("^[0-9a-f]{40}$").MatchString(cfg.Key) {
		return cfg, fmt.Errorf("invalid Inspector service configuration")
	}
	return cfg, nil
}

func main() {
	service := flag.String("service", "", "owner-only JSON configuration for a login-launched viewer")
	locatorRoot := flag.String("locator-root", "", "trusted checkout containing tools/realtime_action/locator.py")
	flag.Parse()
	if *locatorRoot == "" {
		if exe, err := os.Executable(); err == nil && filepath.Base(filepath.Dir(exe)) == "MacOS" {
			*locatorRoot = filepath.Join(filepath.Dir(exe), "..", "Resources")
		}
	}
	var episodes []episode
	seen := map[string]bool{}
	cfg := serviceConfig{Episodes: flag.Args()}
	if *service != "" {
		if flag.NArg() != 0 {
			log.Fatal("-service cannot be combined with episode arguments")
		}
		var err error
		cfg, err = readService(*service)
		if err != nil {
			log.Fatal(err)
		}
	} else {
		var key [20]byte
		if _, err := rand.Read(key[:]); err != nil {
			log.Fatal(err)
		}
		cfg.Key = fmt.Sprintf("%x", key)
	}
	for _, dir := range cfg.Episodes {
		e, err := indexEpisode(dir)
		if err != nil {
			if *service != "" && os.IsNotExist(err) {
				continue
			}
			log.Fatal(err)
		}
		if !seen[e.dir] {
			episodes = append(episodes, e)
			seen[e.dir] = true
		}
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("0.0.0.0", strconv.Itoa(cfg.Port)))
	if err != nil {
		log.Fatal(err)
	}
	base := "/" + cfg.Key
	host := listener.Addr().String()
	if *service == "" {
		_, port, _ := net.SplitHostPort(host)
		addrs, err := net.InterfaceAddrs()
		if err != nil {
			log.Fatal(err)
		}
		for _, addr := range addrs {
			if n, ok := addr.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
				fmt.Printf("http://%s%s/\n", net.JoinHostPort(n.IP.String(), port), base)
			}
		}
	}
	lib := &library{locatorRoot: *locatorRoot, items: episodes, revision: uint64(time.Now().UnixMilli())}
	if *service != "" || flag.NArg() == 0 {
		go func() {
			for round := 0; ; round++ {
				if round%60 == 0 {
					lib.scanHistory()
				} else {
					lib.scanRecent()
				}
				time.Sleep(10 * time.Second)
			}
		}()
	}
	server := http.Server{Handler: lib.handler(host, base), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.Serve(listener))
}
