package screenosd

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/qoli/WindowsAgent/internal/osdxml"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
)

const Version = 1
const Capability = "windows-screen-osd-v1"

var ValidID = regexp.MustCompile("^[0-9a-f]{32}$").MatchString
var validSHA = regexp.MustCompile("^[0-9a-f]{64}$").MatchString

// The host chooses its directory from local application data. None of the
// request fields names an executable, a file, a URL or an input operation.
type Request struct {
	Version      int    `json:"version"`
	ID           string `json:"id"`
	Action       string `json:"action"`
	At           int64  `json:"atMs"`
	Duration     int    `json:"durationSeconds,omitempty"`
	LayoutSHA    string `json:"layoutSha256,omitempty"`
	ReferenceSHA string `json:"referenceSha256,omitempty"`
}

type Status struct {
	Capability string `json:"capability"`
	Version    int    `json:"version"`
	ID         string `json:"id"`
	PID        int    `json:"pid"`
	Updated    int64  `json:"updatedMs"`
	Until      int64  `json:"untilMs,omitempty"`
	Phase      string `json:"phase"`
	Reason     string `json:"reason,omitempty"`
	Requested  int    `json:"requested"`
	Marks      int    `json:"marks"`
	Excluded   bool   `json:"excluded"`
}

func (r Request) valid(now time.Time) bool {
	age := now.UnixMilli() - r.At
	if r.Version != Version || !ValidID(r.ID) || age < -5000 || age > 15000 {
		return false
	}
	switch r.Action {
	case "show":
		return r.Duration >= 1 && r.Duration <= 3600 && validSHA(r.LayoutSHA) &&
			(r.ReferenceSHA == "" || validSHA(r.ReferenceSHA))
	case "clear":
		return r.Duration == 0 && r.LayoutSHA == "" && r.ReferenceSHA == ""
	}
	return false
}

func consume(dir, name, digest string, limit int64) ([]byte, error) {
	data, err := ruleinventory.Read(dir, name, limit)
	if err != nil {
		return nil, errors.New("artifact_unavailable")
	}
	if err = os.Remove(filepath.Join(dir, name)); err != nil {
		return nil, errors.New("artifact_cleanup")
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return nil, errors.New("digest_mismatch")
	}
	return data, nil
}

func (r Request) scene(dir string) (osdxml.Layout, image.Image, error) {
	if !ValidID(r.ID) {
		return osdxml.Layout{}, nil, errors.New("bad_id")
	}
	raw, err := consume(dir, r.ID+".xml", r.LayoutSHA, osdxml.MaxBytes)
	if err != nil {
		return osdxml.Layout{}, nil, err
	}
	layout, err := osdxml.Parse(raw)
	if err != nil {
		return osdxml.Layout{}, nil, errors.New("invalid_xml")
	}
	if len(layout.Tags) == 0 {
		if r.ReferenceSHA != "" {
			return osdxml.Layout{}, nil, errors.New("unexpected_image")
		}
		return layout, nil, nil
	}
	data, err := consume(dir, r.ID+".jpg", r.ReferenceSHA, 32<<20)
	if err != nil {
		return osdxml.Layout{}, nil, err
	}
	size, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || size.Width < 640 || size.Height < 480 || size.Width > 16384 || size.Height > 16384 || size.Width*size.Height > 40_000_000 {
		return osdxml.Layout{}, nil, errors.New("invalid_reference")
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return osdxml.Layout{}, nil, errors.New("invalid_reference")
	}
	return layout, img, nil
}
