// Package bootstrap implements a single operator-authorized runtime transfer.
// It has no handler for paths, archives, Rules, scripts, or remote commands.
package bootstrap

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/qoli/WindowsAgent/internal/releasecatalog"
	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
)

const (
	Protocol    = "windowsagent-setup-v1"
	CatalogFile = "windowsagent-release.json"
	SumsFile    = "SHA256SUMS"
	maxOffer    = 32 << 10
	maxFile     = 96 << 20
	maxTransfer = 384 << 20
)

var version = regexp.MustCompile(`^git-[0-9a-f]{40}(-dirty)?$`)

type Offer struct {
	Protocol   string                 `json:"protocol"`
	Operation  string                 `json:"operation"`
	EnableSFTP bool                   `json:"enableSftp"`
	Catalog    releasecatalog.Catalog `json:"catalog"`
}

func (o Offer) Validate() error {
	if o.Protocol != Protocol || (o.Operation != "install" && o.Operation != "repair") {
		return errors.New("unsupported setup protocol or operation")
	}
	if !version.MatchString(o.Catalog.Version) {
		return errors.New("runtime must identify a Git revision")
	}
	if err := o.Catalog.Validate(); err != nil {
		return err
	}
	var total int64
	for _, a := range o.Catalog.Artifacts {
		if !releasecatalog.InstallArtifact(a) || a.Bytes > maxFile {
			return fmt.Errorf("invalid runtime member %s", a.Name)
		}
		total += a.Bytes
	}
	if total > maxTransfer {
		return errors.New("runtime exceeds setup transfer limit")
	}
	return nil
}

// The exact canonical offer binds the consent code and the local UAC handoff.
func (o Offer) Digest() string {
	b, _ := json.Marshal(o)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func parseOffer(raw []byte) (Offer, error) {
	var o Offer
	if len(raw) > maxOffer {
		return o, errors.New("oversized setup offer")
	}
	if err := rulefs.DecodeJSON(raw, &o); err != nil {
		return o, err
	}
	if err := o.Validate(); err != nil {
		return o, err
	}
	canonical, _ := json.Marshal(o)
	if !bytes.Equal(canonical, raw) {
		return o, errors.New("noncanonical setup offer")
	}
	return o, nil
}

// Metadata is regenerated from the validated catalog, never copied from a peer.
func WriteMetadata(dir string, c releasecatalog.Catalog) error {
	for _, file := range []struct {
		name  string
		write func(io.Writer, releasecatalog.Catalog) error
	}{{CatalogFile, releasecatalog.WriteJSON}, {SumsFile, releasecatalog.WriteSHA256Sums}} {
		f, err := os.OpenFile(filepath.Join(dir, file.name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		if err = errors.Join(file.write(f, c), f.Close()); err != nil {
			return err
		}
	}
	return nil
}

// Verify accepts a closed inventory before transfer and again at the installer.
func Verify(dir string) (releasecatalog.Catalog, error) {
	var c releasecatalog.Catalog
	if err := ruleinventory.Directory(dir); err != nil {
		return c, err
	}
	raw, err := ruleinventory.Read(dir, CatalogFile, maxOffer)
	if err != nil {
		return c, err
	}
	if err = rulefs.DecodeJSON(raw, &c); err != nil {
		return c, err
	}
	if err = (Offer{Protocol: Protocol, Operation: "install", Catalog: c}).Validate(); err != nil {
		return c, err
	}
	sums, err := ruleinventory.Read(dir, SumsFile, maxOffer)
	if err != nil {
		return c, err
	}
	if err = releasecatalog.ValidateSHA256Sums(bytes.NewReader(sums), c); err != nil {
		return c, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return c, err
	}
	if len(entries) != len(c.Artifacts)+2 {
		return c, errors.New("unexpected setup payload members")
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			return c, errors.New("setup member is not a regular file")
		}
	}
	return c, releasecatalog.VerifyDirectory(dir, c)
}

func receive(r io.Reader, dir string, o Offer) error {
	if err := o.Validate(); err != nil {
		return err
	}
	for _, a := range o.Catalog.Artifacts {
		f, err := os.OpenFile(filepath.Join(dir, a.Name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.CopyN(io.MultiWriter(f, h), r, a.Bytes)
		if err = errors.Join(err, f.Close()); err != nil {
			return fmt.Errorf("receive %s: %w", a.Name, err)
		}
		if fmt.Sprintf("%x", h.Sum(nil)) != a.SHA256 {
			return fmt.Errorf("digest mismatch for %s", a.Name)
		}
	}
	// Require an explicit end marker as well as the TLS half-close. A dropped
	// connection just after the last binary must not commit the transaction.
	var commit [32]byte
	if _, err := io.ReadFull(r, commit[:]); err != nil || fmt.Sprintf("%x", commit) != o.Digest() {
		return errors.New("missing setup commit")
	}
	if n, err := r.Read(commit[:1]); n != 0 || err != io.EOF {
		return errors.New("unexpected setup suffix")
	}
	if err := WriteMetadata(dir, o.Catalog); err != nil {
		return err
	}
	_, err := Verify(dir)
	return err
}
