// Package ruleinventory defines the byte identity used by builders, Windows
// installation and pinned Rule snapshots. The file list is portable between
// case-sensitive checkouts and case-insensitive Windows volumes.
package ruleinventory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	Version    = 1
	MaxBytes   = 256 << 20
	MaxEntries = 16384
)

type Entry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Tree struct {
	Entries []Entry
	Dirs    map[string]bool
	Data    map[string][]byte
}

func Hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func ValidHash(s string) bool {
	if len(s) != sha256.Size*2 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

var device = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9¹²³]|lpt[0-9¹²³]|conin\$|conout\$)$`)

func ValidatePath(name string) error {
	if !fs.ValidPath(name) || name == "." || !utf8.ValidString(name) || len(name) > 1024 ||
		strings.ContainsAny(name, `\:*?"<>|`) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return fmt.Errorf("non-portable path %q", name)
	}
	for _, part := range strings.Split(name, "/") {
		base, _, _ := strings.Cut(part, ".")
		if len(part) > 255 || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || device.MatchString(strings.TrimRight(base, " ")) {
			return fmt.Errorf("invalid Windows path component %q", part)
		}
	}
	return nil
}

// Validate checks the order as well as the identities. Directory components
// have exactly one spelling and cannot also be file names.
func Validate(entries []Entry) error {
	if len(entries) > MaxEntries {
		return errors.New("too many inventory entries")
	}
	var total int64
	seen := map[string]string{}
	for i, e := range entries {
		if err := ValidatePath(e.Path); err != nil {
			return err
		}
		if i > 0 && e.Path <= entries[i-1].Path {
			return errors.New("inventory paths must be unique and sorted")
		}
		if e.Size < 0 || e.Size > MaxBytes-total || !ValidHash(e.SHA256) {
			return fmt.Errorf("invalid size or digest for %q", e.Path)
		}
		total += e.Size
		key := ""
		for _, p := range strings.Split(e.Path, "/") {
			key += p
			spelling := key
			if key != e.Path {
				spelling += "/"
			}
			upper := strings.ToUpper(key)
			if previous, ok := seen[upper]; ok && previous != spelling {
				return fmt.Errorf("inventory path collision: %q and %q", previous, spelling)
			}
			seen[upper] = spelling
			key += "/"
		}
	}
	return nil
}

// Digest covers sorted relative UTF-8 names, decimal byte counts and the
// lowercase file SHA-256 values. No directory timestamps or host paths enter it.
func Digest(entries []Entry) string {
	h := sha256.New()
	fmt.Fprintf(h, "windows-rule-inventory-v%d\n", Version)
	for _, e := range entries {
		fmt.Fprintf(h, "%d\x00%s\x00%d\x00%s\n", len(e.Path), e.Path, e.Size, e.SHA256)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func FromFiles(files map[string][]byte) ([]Entry, error) {
	out := make([]Entry, 0, len(files))
	for name, data := range files {
		out = append(out, Entry{name, int64(len(data)), Hash(data)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, Validate(out)
}

func Directory(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || linked(info) {
		return fmt.Errorf("not a plain directory: %s", dir)
	}
	return nil
}

// Read rejects links at every component below the caller's trusted root.
func Read(root, name string, limit int64) ([]byte, error) {
	if err := ValidatePath(name); err != nil {
		return nil, err
	}
	if err := Directory(root); err != nil {
		return nil, err
	}
	parts := strings.Split(name, "/")
	for _, part := range parts[:len(parts)-1] {
		root = filepath.Join(root, part)
		if err := Directory(root); err != nil {
			return nil, err
		}
	}
	path := filepath.Join(root, parts[len(parts)-1])
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	return readFile(path, info, limit)
}

func readFile(path string, info fs.FileInfo, limit int64) ([]byte, error) {
	if !info.Mode().IsRegular() || linked(info) || info.Size() > limit {
		return nil, fmt.Errorf("invalid or oversized file: %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, actual) || actual.Size() != info.Size() || !singleLink(f, actual) {
		return nil, fmt.Errorf("aliased or changed file: %s", path)
	}
	b, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != info.Size() {
		return nil, fmt.Errorf("file changed while reading: %s", path)
	}
	return b, nil
}

// Scan reads a bounded tree. A nil exclude accepts no omissions. Empty
// directories do not identify executable content.
func Scan(ctx context.Context, dir string, keep bool, exclude func(string) bool) (Tree, error) {
	out := Tree{Entries: []Entry{}, Dirs: map[string]bool{}}
	if keep {
		out.Data = map[string][]byte{}
	}
	remaining := int64(MaxBytes)
	count := 0
	err := filepath.WalkDir(dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		count++
		if count > MaxEntries {
			return errors.New("Rule entry limit exceeded")
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if exclude != nil && exclude(rel) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if rel != "." {
			if err = ValidatePath(rel); err != nil {
				return err
			}
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if linked(info) {
			return fmt.Errorf("link in Rule: %s", rel)
		}
		if info.IsDir() {
			out.Dirs[rel] = true
			return nil
		}
		if rel == "." {
			return errors.New("expected Rule directory")
		}
		data, err := readFile(name, info, remaining)
		if err != nil {
			return err
		}
		remaining -= int64(len(data))
		out.Entries = append(out.Entries, Entry{rel, int64(len(data)), Hash(data)})
		if keep {
			out.Data[rel] = data
		}
		return nil
	})
	if err != nil {
		return Tree{}, err
	}
	sort.Slice(out.Entries, func(i, j int) bool { return out.Entries[i].Path < out.Entries[j].Path })
	return out, Validate(out.Entries)
}
