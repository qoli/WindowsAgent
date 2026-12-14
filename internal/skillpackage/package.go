// Package skillpackage reads standard Agent Skill folders. It never executes
// a member. Capture and Companion must derive exactly the same navigation.
package skillpackage

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const (
	MaxSkills  = 32
	maxEntries = 256
	maxBytes   = 16 << 20
	maxGuide   = 1 << 20
)

var (
	namePattern   = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	reserved      = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9¹²³]|lpt[0-9¹²³])(\.|$)`)
	digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type Entry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Entry       string `json:"entry"`
	Download    string `json:"download"`
	SHA256      string `json:"sha256"`
}

func ValidName(name string) bool {
	return len(name) <= 64 && namePattern.MatchString(name) && !reserved.MatchString(name)
}

func base(id, name string) string {
	return "/v1/skills/" + url.PathEscape(id) + "/" + name
}

func (e Entry) Validate(id string) error {
	path := base(id, e.Name)
	if !ValidName(e.Name) || !validDescription(e.Description) || !digestPattern.MatchString(e.SHA256) ||
		e.Entry != path+"/SKILL.md" || e.Download != path+".zip" {
		return errors.New("invalid Skill navigation")
	}
	return nil
}

func validDescription(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && utf8.RuneCountInString(s) <= 1024
}

func description(guide []byte, name string) (string, error) {
	if len(guide) > maxGuide || !utf8.Valid(guide) {
		return "", errors.New("invalid or oversized SKILL.md")
	}
	text := strings.ReplaceAll(string(guide), "\r\n", "\n")
	header, body, ok := strings.Cut(strings.TrimPrefix(text, "---\n"), "\n---\n")
	if !ok || !strings.HasPrefix(text, "---\n") || strings.TrimSpace(body) == "" || len(header) > 32<<10 {
		return "", errors.New("SKILL.md requires frontmatter and instructions")
	}
	var fields map[string]yaml.Node
	if err := yaml.Unmarshal([]byte(header), &fields); err != nil {
		return "", errors.New("invalid SKILL.md frontmatter")
	}
	n, d := fields["name"], fields["description"]
	desc := strings.TrimSpace(d.Value)
	if n.Kind != yaml.ScalarNode || n.Tag != "!!str" || n.Value != name || d.Kind != yaml.ScalarNode || d.Tag != "!!str" || !validDescription(desc) {
		return "", errors.New("SKILL.md requires a matching name and a valid description")
	}
	return desc, nil
}

// Load reads one registered folder. Navigation alone does not buffer the ZIP.
func Load(ruleDir, name string, download bool) (Entry, []byte, error) {
	var buf bytes.Buffer
	var archive io.Writer
	if download {
		archive = &buf
	}
	entry, err := load(ruleDir, name, archive)
	if err != nil {
		return Entry{}, nil, err
	}
	return entry, buf.Bytes(), nil
}

func load(ruleDir, name string, archive io.Writer) (Entry, error) {
	if !ValidName(name) {
		return Entry{}, errors.New("invalid Skill name")
	}
	root := filepath.Join(ruleDir, "Skills", name)
	for _, dir := range []string{ruleDir, filepath.Dir(root), root} {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || linked(info) {
			return Entry{}, errors.New("invalid Skill directory")
		}
	}
	hash := sha256.New()
	var out io.Writer = hash
	if archive != nil {
		out = io.MultiWriter(hash, archive)
	}
	zw := zip.NewWriter(out)
	remaining := int64(maxBytes)
	seen := map[string]bool{}
	var desc string
	err := filepath.WalkDir(root, func(path string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := item.Info()
		if err != nil || linked(info) {
			return errors.New("linked or unreadable Skill member")
		}
		if path == root {
			if !info.IsDir() {
				return errors.New("invalid Skill root")
			}
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		member := filepath.ToSlash(relative)
		key := strings.ToLower(member)
		if len(seen) >= maxEntries || len(member) > 512 || strings.Count(member, "/") > 16 ||
			!safeComponent(item.Name()) || seen[key] {
			return errors.New("unsafe, duplicate or oversized Skill tree")
		}
		seen[key] = true
		if info.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() || info.Size() > remaining || (member == "SKILL.md" && info.Size() > maxGuide) {
			return errors.New("invalid or oversized Skill member")
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		opened, err := file.Stat()
		if err != nil || !os.SameFile(info, opened) || !singleLink(file, opened) {
			return errors.New("linked or replaced Skill file")
		}
		// STORE and fixed metadata keep the digest independent of the OS,
		// checkout times, compression library and local file permissions.
		h := &zip.FileHeader{Name: name + "/" + member, Method: zip.Store, ModifiedDate: 33}
		h.SetMode(0644)
		w, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		var guide bytes.Buffer
		if member == "SKILL.md" {
			w = io.MultiWriter(w, &guide)
		}
		n, err := io.Copy(w, io.LimitReader(file, info.Size()+1))
		if err != nil {
			return err
		}
		end, err := file.Stat()
		if err != nil || n != info.Size() || end.Size() != n || !end.ModTime().Equal(info.ModTime()) {
			return errors.New("Skill member changed while reading")
		}
		remaining -= n
		if member == "SKILL.md" {
			desc, err = description(guide.Bytes(), name)
			return err
		}
		return nil
	})
	if err != nil {
		return Entry{}, fmt.Errorf("read Skill %q: %w", name, err)
	}
	if desc == "" {
		return Entry{}, errors.New("missing SKILL.md")
	}
	if err = zw.Close(); err != nil {
		return Entry{}, err
	}
	path := base(filepath.Base(ruleDir), name)
	return Entry{Name: name, Description: desc, Entry: path + "/SKILL.md", Download: path + ".zip", SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

func safeComponent(s string) bool {
	return utf8.ValidString(s) && !strings.HasPrefix(s, ".") && !strings.HasSuffix(s, ".") &&
		s == strings.TrimSpace(s) && !strings.ContainsAny(s, "\\/:*?\"<>|\x00\r\n") &&
		!reserved.MatchString(s) && s != "__pycache__"
}
