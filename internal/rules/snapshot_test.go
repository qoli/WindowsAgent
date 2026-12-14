package rules

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillFilesStayOutsideActionSnapshots(t *testing.T) {
	root := testRulesRoot(t)
	const id = "CrimsonDesert.exe"
	file := filepath.Join(root, id, RuleFilename)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	registered := strings.Replace(string(data), "{", `{"skills":["Skills/example"],`, 1)
	if err := os.WriteFile(file, []byte(registered), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Resolve(id); err != nil {
		t.Fatalf("foreground polling depended on the missing guide: %v", err)
	}
	if _, err := store.ResolveCapture(id); !errors.Is(err, ErrSkillPublication) {
		t.Fatalf("missing guide on capture: %v", err)
	}
	before, err := store.Pin(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer before.Close()
	folder := filepath.Join(root, id, "Skills", "example")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "SKILL.md"), []byte("---\nname: example\ndescription: Check.\n---\nInspect the report."), 0600); err != nil {
		t.Fatal(err)
	}
	after, err := store.Pin(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer after.Close()
	if before.Version().Generation != after.Version().Generation {
		t.Fatal("publishing a guide changed an Action snapshot")
	}
	if r, err := store.ResolveCapture(id); err != nil || len(r.Skills) != 1 {
		t.Fatalf("new guide unavailable for Capture: %+v %v", r, err)
	}
}

func TestSnapshotPinsLazyChildUntilLastRelease(t *testing.T) {
	root := testRulesRoot(t)
	dir := filepath.Join(root, "CrimsonDesert.exe", "Actions", "inventory")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "main.star")
	write := func(value string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("old")
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	store, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	pin := func() *Snapshot {
		t.Helper()
		s, err := store.Pin(context.Background(), "crimsondesert.exe")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	old := pin()
	defer func() {
		if old.refs > 0 {
			old.Close()
		}
	}()
	if err := old.Retain(); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	same := pin()
	if same.Version().Generation != old.Version().Generation {
		t.Fatal("unstable generation")
	}
	if err := same.Close(); err != nil {
		t.Fatal(err)
	}
	write("new")
	if err := os.Chtimes(name, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	current := pin()
	defer current.Close()
	live, err := store.ResolveAction("crimson-desert/inventory")
	if err != nil {
		t.Fatal(err)
	}
	bind := func(s *Snapshot, want string) Version {
		t.Helper()
		a, err := s.Bind(live)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(a.Root, "main.star"))
		if err != nil || string(data) != want || a.Root == live.Root || a.Version == nil || len(a.Version.PackageSHA256) != 64 || len(a.Version.Generation) != 64 {
			t.Fatalf("child %q version %+v err %v", data, a.Version, err)
		}
		return *a.Version
	}
	before, after := bind(old, "old"), bind(current, "new")
	if before.Generation == after.Generation || before.PackageSHA256 == after.PackageSHA256 {
		t.Fatal("undetected replacement with matching length and timestamp")
	}
	if bind(old, "old") != before {
		t.Fatal("mutated pinned bytes")
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old.Root()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retained snapshot: %v", err)
	}
	if _, err := old.Bind(live); err == nil || old.Retain() == nil {
		t.Fatal("reused closed snapshot")
	}
}

func TestSnapshotRejectsNewPackagesAndChangedEligibility(t *testing.T) {
	root := testRulesRoot(t)
	store, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	old, err := store.Pin(context.Background(), "CrimsonDesert.exe")
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	dir := filepath.Join(root, "CrimsonDesert.exe", "Actions", "inventory")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	a, err := store.ResolveAction("crimson-desert/inventory")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Bind(a); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("accepted post-admission package: %v", err)
	}
	fresh, err := store.Pin(context.Background(), "CrimsonDesert.exe")
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	for _, change := range []func(*Action){
		func(a *Action) { a.ID = "game/new" },
		func(a *Action) { a.RuleID = "Elsewhere.exe" },
		func(a *Action) { a.Runtime = "some-new-runtime" },
		func(a *Action) { a.Execution.Completion = CompletionStream },
		func(a *Action) { a.Exposure = ActionExposureInternal },
		func(a *Action) { a.RuntimeProfile = "new-profile" },
	} {
		modified := a
		change(&modified)
		if _, err := fresh.Bind(modified); err == nil {
			t.Fatalf("accepted changed contract: %+v", modified)
		}
	}
	a.SequenceEligible = true
	bound, err := fresh.Bind(a)
	if err != nil || bound.SequenceEligible {
		t.Fatalf("acquired new eligibility: %+v err %v", bound, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.Pin(ctx, "CrimsonDesert.exe"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled snapshot: %v", err)
	}
}

func TestSnapshotRejectsSymlinks(t *testing.T) {
	root := testRulesRoot(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "CrimsonDesert.exe", "linked")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	store, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := store.Pin(context.Background(), "CrimsonDesert.exe"); err == nil {
		s.Close()
		t.Fatal("followed symlink")
	}
}
