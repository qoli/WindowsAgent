package rules

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/qoli/WindowsAgent/internal/ruleinventory"
)

// Identity binds evidence to the exact Rule bytes used by an invocation.
// A deployment ID is intentionally absent. Reactivating identical bytes
// changes the deployment ID but preserves this execution precondition.
type Identity struct {
	ID         string `json:"id"`
	Generation string `json:"generation"`
}

func (i Identity) Validate() error {
	if !ValidID(i.ID) || !ruleinventory.ValidHash(i.Generation) {
		return errors.New("expectedRule requires a canonical executable ID and lowercase SHA-256 generation")
	}
	return nil
}

type GenerationConflict struct {
	Expected Identity `json:"expected"`
	Actual   Identity `json:"actual"`
}

func (e *GenerationConflict) Error() string { return "the pinned Rule does not match expectedRule" }

// CheckExpected is called on the actual execution snapshot, before admission.
func (s *Snapshot) CheckExpected(expected *Identity) error {
	if expected == nil {
		return nil
	}
	if err := expected.Validate(); err != nil {
		return err
	}
	if s == nil {
		return errors.New("missing Rule snapshot for expectedRule")
	}
	actual := Identity{ID: s.rule, Generation: s.generation}
	if *expected != actual {
		return &GenerationConflict{Expected: *expected, Actual: actual}
	}
	return nil
}

type InvocationRef struct {
	InvocationID string `json:"invocationId"`
	Generation   string `json:"generation"`
}

// InstalledStatus contains only published metadata. Invocation references
// may name an older generation that is still in use.
type InstalledStatus struct {
	Activation
	RuleID               string          `json:"ruleId"`
	SchemaVersion        int             `json:"schemaVersion"`
	ActionCount          int             `json:"actionCount"`
	PublicActionCount    int             `json:"publicActionCount"`
	SupportsExpectedRule bool            `json:"supportsExpectedRule"`
	ActiveInvocations    []InvocationRef `json:"activeInvocations"`
}

type InstallationList struct {
	Rules []InstalledStatus `json:"rules"`
}

var ErrInvalidSelection = errors.New("invalid active Rule selection")

func (s *Store) matchedResolution(id, description string) Resolution {
	r := matchedResolution(id, description)
	if entry, ok := s.active[id]; ok {
		r.SchemaVersion = SchemaVersion
		r.Generation = entry.Generation
	}
	return r
}

// ResolveCapture checks bytes on the same selection that supplied the
// foreground metadata. An invalid installation must not appear unmatched.
func (s *Store) ResolveCapture(ctx context.Context, exe string) (Resolution, error) {
	view, err := s.View()
	if err != nil {
		return Resolution{}, fmt.Errorf("%w: %v", ErrInvalidSelection, err)
	}
	r, err := view.Resolve(exe)
	if err != nil {
		if view.installed && exe != "" {
			return Resolution{}, fmt.Errorf("%w: %v", ErrInvalidSelection, err)
		}
		return Resolution{}, err
	}
	if r.Status == StatusMatched {
		if err = view.VerifySelection(ctx, r.ID); err != nil {
			return Resolution{}, fmt.Errorf("%w: %v", ErrInvalidSelection, err)
		}
	}
	return r, nil
}

// CatalogView keeps every field and lazy package lookup on one index.
func (s *Store) CatalogView(ctx context.Context, id string) (*Store, error) {
	view, err := s.View()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSelection, err)
	}
	if view.installed {
		if _, ok := view.active[id]; !ok {
			return nil, fs.ErrNotExist
		}
		if err = view.VerifySelection(ctx, id); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidSelection, err)
		}
	}
	return view, nil
}

// Status is independent of the current foreground and exposes no paths.
func (s *Store) Status(ctx context.Context, id string) (InstalledStatus, error) {
	var result InstalledStatus
	view, err := s.CatalogView(ctx, id)
	if err != nil {
		return result, err
	}
	entry, ok := view.active[id]
	if !ok {
		return result, fs.ErrNotExist
	}
	desc, err := view.readDescriptor(id)
	if err != nil {
		return result, fmt.Errorf("%w: %v", ErrInvalidSelection, err)
	}
	result = InstalledStatus{Activation: entry, RuleID: id, SchemaVersion: SchemaVersion, ActionCount: len(desc.Actions), SupportsExpectedRule: true, ActiveInvocations: []InvocationRef{}}
	for _, action := range desc.Actions {
		if resolvedActionExposure(action.Exposure) == ActionExposurePublic {
			result.PublicActionCount++
		}
	}
	return result, nil
}
