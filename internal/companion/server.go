// Package companion serves a paired, read-only Skill independently of Capture.
package companion

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"regexp"

	"github.com/qoli/WindowsAgent/internal/strictjson"
	js "github.com/santhosh-tekuri/jsonschema/v6"
)

type Object = map[string]any
type Failure struct {
	Code       string `json:"code"`
	Status     int    `json:"-"`
	RetryAfter int    `json:"retryAfterSeconds,omitempty"`
}
type Call func(context.Context, Object) (Object, *Failure)
type Operation struct {
	Input  Object `json:"inputSchema"`
	Output Object `json:"outputSchema"`
	Run    Call   `json:"-"`
}
type Metadata struct {
	ID                 string   `json:"id"`
	Version            string   `json:"version"`
	Description        string   `json:"description"`
	Effects            []string `json:"effects"`
	RequiresForeground bool     `json:"requiresForeground"`
}
type Skill struct {
	Metadata
	Guide      string               `json:"SKILL.md"`
	Operations map[string]Operation `json:"operations"`
}
type Server struct {
	routes map[string]http.HandlerFunc
	auth   [sha256.Size]byte
	Digest string
}

func ID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type localOnly struct{}

func (localOnly) Load(string) (any, error) { return nil, http.ErrNotSupported }
func compile(schema Object) (*js.Schema, error) {
	data, err := json.Marshal(schema)
	if err != nil {
		return nil, err
	}
	doc, err := js.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	c := js.NewCompiler()
	c.UseLoader(localOnly{})
	const url = "https://companion.invalid/schema"
	if err = c.AddResource(url, doc); err != nil {
		return nil, err
	}
	return c.Compile(url)
}

func New(skill Skill, auth [32]byte, account map[string]Operation) (*Server, error) {
	s := &Server{auth: auth, routes: map[string]http.HandlerFunc{}}
	bundle, err := json.Marshal(skill)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(bundle)
	s.Digest = hex.EncodeToString(digest[:])
	catalog, _ := json.Marshal(Object{"protocol": 1, "skills": []Metadata{skill.Metadata}})
	base := "/v1/skills/" + skill.ID + "/versions/" + skill.Version
	for path, data := range map[string][]byte{"/v1/skills": catalog, base: bundle} {
		s.routes["GET "+path] = func(w http.ResponseWriter, r *http.Request) { w.Write(data) }
	}
	for prefix, ops := range map[string]map[string]Operation{base + "/operations/": skill.Operations, "/v1/account/": account} {
		for name, op := range ops {
			if !regexp.MustCompile("^[a-z][a-z0-9-]+$").MatchString(name) || op.Run == nil {
				return nil, http.ErrNotSupported
			}
			in, err := compile(op.Input)
			if err != nil {
				return nil, err
			}
			out, err := compile(op.Output)
			if err != nil {
				return nil, err
			}
			s.routes["POST "+prefix+name] = func(w http.ResponseWriter, r *http.Request) {
				id := ID()
				fail := func(f *Failure) {
					w.WriteHeader(f.Status)
					json.NewEncoder(w).Encode(Object{"requestId": id, "error": f})
				}
				raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
				var req Object
				if r.Header.Get("Content-Type") != "application/json" || err != nil || strictjson.Validate(raw) != nil || json.Unmarshal(raw, &req) != nil || req == nil || in.Validate(req) != nil {
					fail(&Failure{Code: "INVALID_INPUT", Status: 400})
					return
				}
				result, f := op.Run(r.Context(), req)
				if f != nil {
					fail(f)
					return
				}
				encoded, err := json.Marshal(result)
				var v any
				if err != nil || json.Unmarshal(encoded, &v) != nil || out.Validate(v) != nil {
					fail(&Failure{Code: "INVALID_PROVIDER_RESULT", Status: 502})
					return
				}
				json.NewEncoder(w).Encode(Object{"requestId": id, "skillId": skill.ID, "version": skill.Version, "result": result})
			}
		}
	}
	return s, nil
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	fail := func(status int, code string) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(Object{"requestId": ID(), "error": Object{"code": code}})
	}
	t := r.Header.Get("Authorization")
	if len(t) != 71 || t[:7] != "Bearer " {
		fail(401, "PAIRING_REQUIRED")
		return
	}
	sum := sha256.Sum256([]byte(t[7:]))
	if subtle.ConstantTimeCompare(s.auth[:], sum[:]) != 1 {
		fail(401, "PAIRING_REQUIRED")
		return
	}
	h, ok := s.routes[r.Method+" "+r.URL.EscapedPath()]
	if !ok || r.URL.RawQuery != "" {
		fail(404, "SKILL_VERSION_OR_OPERATION_UNAVAILABLE")
		return
	}
	h(w, r)
}
