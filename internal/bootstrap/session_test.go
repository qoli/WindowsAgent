package bootstrap

import (
	"bytes"
	"context"
	"debug/pe"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/releasecatalog"
)

func fixture(t *testing.T) (string, Offer) {
	t.Helper()
	dir := t.TempDir()
	for _, spec := range releasecatalog.Specs() {
		subsystem := uint16(2)
		if spec.Subsystem == releasecatalog.SubsystemConsole {
			subsystem = 3
		}
		b := make([]byte, 128)
		copy(b, "MZ")
		binary.LittleEndian.PutUint32(b[60:], 128)
		buf := bytes.NewBuffer(b)
		buf.WriteString("PE\x00\x00")
		opt := pe.OptionalHeader64{Magic: 0x20b, NumberOfRvaAndSizes: 16, Subsystem: subsystem}
		file := pe.FileHeader{Machine: pe.IMAGE_FILE_MACHINE_AMD64, SizeOfOptionalHeader: uint16(binary.Size(opt))}
		if err := binary.Write(buf, binary.LittleEndian, file); err != nil {
			t.Fatal(err)
		}
		if err := binary.Write(buf, binary.LittleEndian, opt); err != nil {
			t.Fatal(err)
		}
		buf.WriteString(spec.Name)
		if err := os.WriteFile(filepath.Join(dir, spec.Name), buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := releasecatalog.Generate(dir, "git-"+strings.Repeat("a", 40))
	if err != nil {
		t.Fatal(err)
	}
	if err = WriteMetadata(dir, c); err != nil {
		t.Fatal(err)
	}
	if _, err = Verify(dir); err != nil {
		t.Fatal(err)
	}
	return dir, Offer{Protocol: Protocol, Operation: "install", Catalog: c}
}

func TestPairedSetup(t *testing.T) {
	for _, test := range []string{"install", "repair", "pin", "deny", "wrong-code", "tamper", "installer-failure", "lost-ack"} {
		t.Run(test, func(t *testing.T) {
			dir, o := fixture(t)
			if test == "repair" {
				o.Operation = "repair"
				o.EnableSFTP = true
			}
			stageRoot := t.TempDir()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			s, err := listen(netip.MustParseAddr("127.0.0.1"), Lifetime)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			ticket := s.Ticket
			if test == "pin" {
				ticket.Pin = strings.Repeat("1", 64)
			}
			result := make(chan error, 1)
			input := make(chan string, 1)
			withdrawn, approved, applied := false, false, false
			clientDone := make(chan struct{})
			client, disconnect := context.WithCancel(ctx)
			defer disconnect()
			go func() {
				result <- s.Serve(ctx, stageRoot, func() { withdrawn = true }, func(wait context.Context, received Offer) (string, error) {
					if !withdrawn || received.Digest() != o.Digest() {
						return "", errors.New("wrong proposal")
					}
					approved = true
					select {
					case <-wait.Done():
						return "", wait.Err()
					case code := <-input:
						if test == "deny" {
							return "", errors.New("declined")
						}
						if test == "wrong-code" {
							return "not a code", nil
						}
						if test == "tamper" {
							f := filepath.Join(dir, o.Catalog.Artifacts[0].Name)
							if err := os.WriteFile(f, bytes.Repeat([]byte{0}, int(o.Catalog.Artifacts[0].Bytes)), 0600); err != nil {
								return "", err
							}
						}
						return code, nil
					}
				}, func(install context.Context, stage string, received Offer) error {
					applied = true
					if install.Err() != nil || filepath.Dir(stage) != stageRoot || received.Digest() != o.Digest() {
						return errors.New("bad application")
					}
					c, err := Verify(stage)
					if err != nil || c.Version != o.Catalog.Version {
						return errors.New("bad payload")
					}
					if test == "installer-failure" {
						return errors.New("UAC declined")
					}
					if test == "lost-ack" {
						disconnect()
						<-clientDone
						return install.Err()
					}
					return nil
				})
			}()
			shown := ""
			receipt, submitErr := submit(client, ticket, dir, o, func(code string) { shown = code; input <- code })
			close(clientDone)
			serverErr := <-result
			success := test == "install" || test == "repair"
			wantApply := success || test == "installer-failure" || test == "lost-ack"
			if success && (submitErr != nil || serverErr != nil || receipt.State != "installed" || receipt.Digest != o.Digest()) {
				t.Fatalf("client %v, server %v, receipt %+v", submitErr, serverErr, receipt)
			}
			if !success && test != "lost-ack" && (submitErr == nil || serverErr == nil) {
				t.Fatalf("unexpected success: %v, %v", submitErr, serverErr)
			}
			if !withdrawn || applied != wantApply || approved != (test != "pin") || (len(shown) == 12) != approved {
				t.Fatalf("withdrawn %v, approved %v, applied %v, client %v, server %v", withdrawn, approved, applied, submitErr, serverErr)
			}
			if test == "lost-ack" && (submitErr == nil || !strings.Contains(submitErr.Error(), "unconfirmed")) {
				t.Errorf("lost receipt: %v", submitErr)
			}
			if files, err := os.ReadDir(stageRoot); err != nil || len(files) != 0 {
				t.Fatal("stage retained", err)
			}
			if conn, err := net.DialTimeout("tcp4", ticket.Address, time.Second); err == nil {
				conn.Close()
				t.Fatal("listener reused")
			}
		})
	}
}

func TestClosedInvitation(t *testing.T) {
	for _, d := range []time.Duration{-time.Second, Lifetime} {
		s, err := listen(netip.MustParseAddr("127.0.0.1"), d)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if d > 0 {
			cancel()
		}
		err = s.Serve(ctx, t.TempDir(), nil, nil, nil)
		cancel()
		if err == nil {
			t.Fatal("served a closed invitation")
		}
	}
}

func TestInventoryAndWireBoundaries(t *testing.T) {
	dir, o := fixture(t)
	encoded, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{
		append([]byte(" "), encoded...), append(encoded, 0),
		bytes.Replace(encoded, []byte("install\""), []byte("exec\""), 1),
		bytes.Replace(encoded, []byte("windows-action-osd.exe"), []byte("../windows-action-osd.exe"), 1),
		bytes.Replace(encoded, []byte("runtime-optional"), []byte("operator"), 1),
		bytes.Replace(encoded, []byte("git-"), []byte("tag-"), 1),
		bytes.Replace(encoded, []byte("{"), []byte(`{"path":"x",`), 1),
		bytes.Repeat([]byte("x"), maxOffer+1),
	} {
		if _, err := parseOffer(bad); err == nil {
			t.Error("bad offer accepted")
		}
	}
	var b bytes.Buffer
	for _, a := range o.Catalog.Artifacts {
		raw, err := os.ReadFile(filepath.Join(dir, a.Name))
		if err != nil {
			t.Fatal(err)
		}
		b.Write(raw)
	}
	digest, _ := hex.DecodeString(o.Digest())
	b.Write(digest)
	full := b.Bytes()
	for _, bad := range [][]byte{full[:3], full[:len(full)-32], full[:len(full)-1], append(full, 0)} {
		if err := receive(bytes.NewReader(bad), t.TempDir(), o); err == nil {
			t.Error("bad commit accepted")
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "extra.ps1"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(dir); err == nil {
		t.Error("accepted extra member")
	}
	o.Catalog.Artifacts[0].Bytes = maxFile + 1
	if err := o.Validate(); err == nil {
		t.Error("accepted oversized member")
	}
	for _, b := range [][]byte{{0, 0, 0, 0}, {1, 0, 0, 0}, {0, 0, 0, 1}} {
		if _, err := readFrame(bytes.NewReader(b)); err == nil {
			t.Error("bad frame")
		}
	}
}
