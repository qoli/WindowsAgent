package clipboardcopy

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

type sectionSource struct {
	*device
	text string
}

func (s sectionSource) read(seq, pid uint32) (string, error) {
	_, err := s.device.read(seq, pid)
	return s.text, err
}

func TestSectionsRequireBothOptionsAndOneAnchoredField(t *testing.T) {
	if p, err := CompileSections("", ""); err != nil || p != nil {
		t.Fatal(p, err)
	}
	for _, args := range [][2]string{
		{"", "--"}, {"\\A(a)\\z", ""}, {"\\A(a)\\z", "\n"}, {"(a)\\z", "--"},
		{"\\A(a)", "--"}, {"\\A(a)(b)\\z", "--"}, {"\\A(a*)\\z", "--"},
		{"\\A(a)\\z", strings.Repeat("x", 33)},
	} {
		if _, err := CompileSections(args[0], args[1]); err == nil {
			t.Fatal(args)
		}
	}
}

func TestSectionedCopyIsOneFreshProjection(t *testing.T) {
	header, err := Compile("\\ALabel: ([a-z]+)\\r?\\n")
	if err != nil {
		t.Fatal(err)
	}
	sections, err := CompileSections("\\AValue: ([^\\r\\n]+)\\z", "--")
	if err != nil {
		t.Fatal(err)
	}
	copy := func(text, issue string) (map[string]any, error) {
		d := &device{issue: issue}
		req := Request{PID: 12, X: 30, Y: 40, Pattern: header, Sections: sections, CheckForeground: func() error { return nil }}
		out, err := run(context.Background(), d, req, sectionSource{d, text}, func(context.Context, time.Duration) error { return nil })
		if d.presses != 1 || d.releases != 1 || d.down || d.reads > 1 {
			t.Fatal(d)
		}
		return out, err
	}
	const sample = "Label: sample\n--\nValue: 測試\nValue: 12\n--\nValue: xyz\n"
	ok, err := copy(sample, "")
	// Cross-language fixture for the NUL / LF projection used by the Harness.
	const fingerprint = "1a4fcfd1260da66633ed01a18170dfec0ff862e2204a15a7d6ddfbcfab09fe89"
	if err != nil || fmt.Sprint(ok["sections"]) != "[[] [測試 12] [xyz]]" || ok["fingerprint"] != fingerprint || strings.Contains(fmt.Sprint(ok), "Value:") {
		t.Fatal(ok, err)
	}
	for _, s := range []string{strings.ReplaceAll(sample, "\n", "\r\n"), strings.TrimSuffix(sample, "\n"), strings.ReplaceAll(sample, "\n", "\n\n")} {
		v, err := copy(s, "")
		if err != nil || ok["fingerprint"] != v["fingerprint"] {
			t.Fatal(v, err)
		}
	}
	for _, s := range []string{strings.Replace(sample, "12", "13", 1), strings.Replace(sample, "sample", "other", 1), strings.Replace(sample, "--\nValue: xyz", "Value: xyz", 1)} {
		v, err := copy(s, "")
		if err != nil || ok["fingerprint"] == v["fingerprint"] {
			t.Fatal(v, err)
		}
	}
	for _, issue := range []string{"owner", "race", "missing-header", "unchanged"} {
		value := sample
		if issue == "missing-header" {
			value = "other\n" + sample
		}
		v, err := copy(value, issue)
		if issue == "unchanged" {
			if err != nil || len(v) != 1 || v["status"] != "NO_UPDATE" {
				t.Fatal(v, err)
			}
		} else if err == nil || v != nil {
			t.Fatal(issue, v, err)
		}
	}
	for _, tail := range []string{
		"Value: only\n", "--\nprivate", "--\nValue: private\x00", "--\nValue: private\r",
		"--\nValue: " + strings.Repeat("x", 129), strings.Repeat("--\n", 16),
		"--\n" + strings.Repeat("Value: x\n", 49), "--\n" + strings.Repeat("Value: "+strings.Repeat("x", 128)+"\n", 32),
	} {
		if v, err := copy("Label: sample\n"+tail, ""); err == nil || v != nil || strings.Contains(err.Error(), "private") {
			t.Fatal(v, err)
		}
	}
}
