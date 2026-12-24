package inputaction

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/qoli/WindowsAgent/internal/clipboardcopy"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/keybinding"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

const recentReleasedLeaseLimit = 64

type Controller struct {
	bindings             keybinding.Registry
	driver               windowsinput.Driver
	foreground           func() (foreground.Info, error)
	mu                   sync.Mutex
	activeLease          *keyLease
	recentReleasedLeases map[string]*keyLease
	releasedLeaseOrder   []string
}

const DirectSchemaVersion = 1

// ExpectedForeground pins one direct keyboard operation to the foreground process that
// the caller deliberately observed before requesting input.
type ExpectedForeground = foreground.Identity

// DirectPressRequest exposes the game-neutral key runtime without requiring a
// Rule package.
type DirectPressRequest struct {
	SchemaVersion      uint32             `json:"schemaVersion"`
	ExpectedForeground ExpectedForeground `json:"expectedForeground"`
	Operation          string             `json:"operation,omitempty"`
	Keys               []string           `json:"keys,omitempty"`
	Text               string             `json:"text,omitempty"`
	Key                string             `json:"key,omitempty"`
	HoldMS             uint32             `json:"holdMs,omitempty"`
}

type DirectPressResult struct {
	SchemaVersion uint32             `json:"schemaVersion"`
	Operation     string             `json:"operation"`
	Foreground    ExpectedForeground `json:"foreground"`
	Keys          []KeyReceipt       `json:"keys,omitempty"`
	Characters    int                `json:"characters,omitempty"`
	Key           string             `json:"key,omitempty"`
	Backend       string             `json:"backend"`
	ScanCode      uint16             `json:"scanCode"`
	Extended      bool               `json:"extended"`
	HoldMS        int64              `json:"holdMs"`
}

// Error preserves a stable machine-readable failure boundary for direct key
// input while retaining the underlying diagnostic cause.
type Error = windowsinput.Error

func (request DirectPressRequest) Validate() error {
	if request.SchemaVersion != DirectSchemaVersion {
		return errors.New("direct key press schemaVersion must equal 1")
	}
	if err := request.ExpectedForeground.Validate(); err != nil {
		return err
	}
	return request.validateOperation()
}

// PressDirect executes one bounded keyboard operation against an exact
// caller-observed foreground process. Success proves injection, not an
// application or user-goal postcondition.
func (c *Controller) PressDirect(ctx context.Context, request DirectPressRequest) (DirectPressResult, error) {
	if c == nil || ctx == nil {
		return DirectPressResult{}, errors.New("input Action controller and context are required")
	}
	if err := request.Validate(); err != nil {
		return DirectPressResult{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return DirectPressResult{}, err
	}
	if request.Operation != "" && request.Operation != "press" {
		return c.gestureLocked(ctx, request)
	}
	evidence, observed, err := c.pressLocked(ctx, resolvedBinding{key: request.Key}, request.HoldMS, request.ExpectedForeground, nil)
	if err != nil {
		return DirectPressResult{}, err
	}
	return DirectPressResult{
		SchemaVersion: DirectSchemaVersion, Operation: "press", Foreground: foregroundIdentity(observed),
		Key: evidence.Key, Backend: evidence.Backend, ScanCode: evidence.ScanCode,
		Extended: evidence.Extended, HoldMS: evidence.HoldMS,
	}, nil
}

type keyLease struct {
	id            string
	ruleID        string
	selection     string
	resolved      []resolvedBinding
	evidence      []windowsinput.Evidence
	leaseMS       uint32
	timer         *time.Timer
	state         string
	releaseReason string
	releaseErr    error
	generation    uint64
}

func NewController(bindings keybinding.Registry, driver windowsinput.Driver, foregroundSnapshot func() (foreground.Info, error)) (*Controller, error) {
	if driver == nil || foregroundSnapshot == nil {
		return nil, errors.New("Windows input driver and foreground resolver are required")
	}
	return &Controller{
		bindings:             bindings,
		driver:               driver,
		foreground:           foregroundSnapshot,
		recentReleasedLeases: make(map[string]*keyLease),
	}, nil
}

func (c *Controller) Run(ctx context.Context, pkg *Package, inputs map[string]any, ruleID string) (json.RawMessage, error) {
	if c == nil || ctx == nil || pkg == nil {
		return nil, errors.New("input Action controller, context, and package are required")
	}
	if inputs == nil {
		return nil, errors.New("input Action inputs object is required")
	}
	if err := pkg.ValidateInput(inputs); err != nil {
		return nil, fmt.Errorf("validate input Action inputs: %w", err)
	}
	selection, err := selectBinding(pkg.Manifest.Selector, inputs)
	if err != nil {
		return nil, err
	}
	binding, ok := pkg.Manifest.Bindings[selection]
	if !ok {
		return nil, fmt.Errorf("input Action selector resolved undeclared binding %q", selection)
	}
	if pkg.Manifest.Gesture.Type == clipboardcopy.Gesture {
		return c.runCopy(ctx, pkg, inputs, ruleID, selection)
	}
	if pkg.Manifest.Gesture.Type == "lease" {
		return c.runLease(ctx, pkg, inputs, ruleID, selection, binding)
	}
	holdMS, err := resolveHoldMS(pkg.Manifest.Gesture, inputs)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	before, err := c.foreground()
	if err != nil {
		return nil, fmt.Errorf("resolve foreground before input Action: %w", err)
	}
	if !strings.EqualFold(before.ExecutableName, ruleID) {
		return nil, fmt.Errorf("foreground executable is %q, expected owning Rule %q", before.ExecutableName, ruleID)
	}
	bindings, err := c.stableBindings(ctx, pkg.Manifest.BindingSource, ruleID, binding)
	if err != nil {
		return nil, err
	}
	resolved := bindings[0]
	evidence, _, err := c.pressLocked(ctx, resolved, holdMS, ExpectedForeground{ExecutableName: ruleID}, &before)
	if err != nil {
		return nil, err
	}
	result := map[string]any{
		"schemaVersion": 1, "selection": selection,
		"bindingSource": pkg.Manifest.BindingSource.Type,
		"key":           resolved.key, "backend": evidence.Backend,
		"scanCode": int64(evidence.ScanCode), "extended": evidence.Extended, "holdMs": evidence.HoldMS,
	}
	if resolved.control != "" {
		result["control"] = resolved.control
	}
	resolved.addEvidence(result)
	if err := pkg.ValidateOutput(result); err != nil {
		return nil, fmt.Errorf("validate input Action output: %w", err)
	}
	return json.Marshal(result)
}

func (c *Controller) pressLocked(ctx context.Context, resolved resolvedBinding, holdMS uint32, expected ExpectedForeground, observedBefore *foreground.Info) (windowsinput.Evidence, foreground.Info, error) {
	var before foreground.Info
	if observedBefore == nil {
		observed, err := c.foreground()
		if err != nil {
			return windowsinput.Evidence{}, foreground.Info{}, directError("INPUT_FOREGROUND_UNAVAILABLE", "resolving-foreground", fmt.Errorf("resolve foreground before input Action: %w", err))
		}
		before = observed
	} else {
		before = *observedBefore
	}
	if !matchesExpectedForeground(before, expected) {
		return windowsinput.Evidence{}, foreground.Info{}, directError("INPUT_FOREGROUND_MISMATCH", "validating-foreground", fmt.Errorf(
			"foreground process is %s pid %d, expected %s pid %d",
			before.ExecutableName, before.ProcessID, expected.ExecutableName, expected.ProcessID,
		))
	}
	current, err := c.foreground()
	if err != nil {
		return windowsinput.Evidence{}, foreground.Info{}, directError("INPUT_FOREGROUND_UNAVAILABLE", "revalidating-foreground", fmt.Errorf("revalidate foreground before input injection: %w", err))
	}
	if !sameForeground(before, current) || !matchesExpectedForeground(current, expected) {
		return windowsinput.Evidence{}, foreground.Info{}, directError("INPUT_FOREGROUND_CHANGED", "revalidating-foreground", errors.New("foreground process changed before input injection"))
	}
	if c.activeLease != nil {
		// An adapter may use a different spelling of the same physical key.
		code, err := windowsinput.VirtualKey(resolved.key)
		if err != nil {
			return windowsinput.Evidence{}, foreground.Info{}, err
		}
		for _, held := range c.activeLease.resolved {
			if held.virtualKey == code {
				return windowsinput.Evidence{}, foreground.Info{}, directError("INPUT_KEY_CONFLICT", "preflighting-input", fmt.Errorf("press Action key %s conflicts with active key hold lease %q", resolved.key, c.activeLease.id))
			}
		}
	}
	evidence, err := c.driver.Press(ctx, windowsinput.PressRequest{Key: resolved.key, Hold: time.Duration(holdMS) * time.Millisecond})
	if err != nil {
		var releaseError *windowsinput.ReleaseError
		if errors.As(err, &releaseError) {
			return windowsinput.Evidence{}, foreground.Info{}, directError("INPUT_RELEASE_FAILED", "releasing-input", fmt.Errorf("press input Action key %s: %w", resolved.key, err))
		}
		return windowsinput.Evidence{}, foreground.Info{}, directError("INPUT_INJECTION_FAILED", "injecting-input", fmt.Errorf("press input Action key %s: %w", resolved.key, err))
	}
	return evidence, current, nil
}

func directError(code, stage string, cause error) error {
	return &Error{Code: code, Stage: stage, Cause: cause}
}

func matchesExpectedForeground(observed foreground.Info, expected ExpectedForeground) bool {
	return strings.EqualFold(observed.ExecutableName, expected.ExecutableName) &&
		(expected.ProcessID == 0 || observed.ProcessID == expected.ProcessID) &&
		(expected.ExecutablePath == "" || strings.EqualFold(filepath.Clean(observed.ExecutablePath), filepath.Clean(expected.ExecutablePath)))
}

func foregroundIdentity(info foreground.Info) ExpectedForeground {
	return ExpectedForeground{ProcessID: info.ProcessID, ExecutableName: info.ExecutableName, ExecutablePath: info.ExecutablePath}
}

func (c *Controller) runLease(ctx context.Context, pkg *Package, inputs map[string]any, ruleID, selection string, binding Binding) (json.RawMessage, error) {
	operationValue, ok := inputs[pkg.Manifest.Gesture.OperationField]
	if !ok {
		return nil, fmt.Errorf("lease input Action operation field %q is missing", pkg.Manifest.Gesture.OperationField)
	}
	operation, ok := operationValue.(string)
	if !ok || (operation != "START" && operation != "RENEW" && operation != "STOP") {
		return nil, fmt.Errorf("lease input Action operation field %q must be START, RENEW, or STOP", pkg.Manifest.Gesture.OperationField)
	}
	if operation == "START" {
		return c.startLease(ctx, pkg, ruleID, selection, binding)
	}
	leaseValue, ok := inputs[pkg.Manifest.Gesture.LeaseIDField]
	if !ok {
		return nil, fmt.Errorf("lease input Action lease field %q is missing", pkg.Manifest.Gesture.LeaseIDField)
	}
	leaseID, ok := leaseValue.(string)
	if !ok || strings.TrimSpace(leaseID) == "" || strings.TrimSpace(leaseID) != leaseID {
		return nil, fmt.Errorf("lease input Action lease field %q must be a canonical string", pkg.Manifest.Gesture.LeaseIDField)
	}
	if operation == "STOP" {
		return c.stopLease(ctx, pkg, ruleID, selection, leaseID)
	}
	return c.renewLease(ctx, pkg, ruleID, selection, leaseID)
}

func (c *Controller) startLease(ctx context.Context, pkg *Package, ruleID, selection string, binding Binding) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeLease != nil {
		return nil, fmt.Errorf("key hold lease %q is already active", c.activeLease.id)
	}
	before, err := c.foreground()
	if err != nil {
		return nil, fmt.Errorf("resolve foreground before key hold lease: %w", err)
	}
	if !strings.EqualFold(before.ExecutableName, ruleID) {
		return nil, fmt.Errorf("foreground executable is %q, expected owning Rule %q", before.ExecutableName, ruleID)
	}
	resolved, err := c.stableBindings(ctx, pkg.Manifest.BindingSource, ruleID, binding)
	if err != nil {
		return nil, err
	}
	current, err := c.foreground()
	if err != nil {
		return nil, fmt.Errorf("revalidate foreground before key hold injection: %w", err)
	}
	if !sameForeground(before, current) || !strings.EqualFold(current.ExecutableName, ruleID) {
		return nil, errors.New("foreground process changed before key hold injection")
	}
	leaseID, err := newLeaseID()
	if err != nil {
		return nil, err
	}
	evidence := make([]windowsinput.Evidence, 0, len(resolved))
	for _, item := range resolved {
		itemEvidence, downErr := c.driver.KeyDown(ctx, windowsinput.KeyRequest{Key: item.key})
		if downErr != nil {
			var releaseErrors []error
			for index := len(evidence) - 1; index >= 0; index-- {
				if _, releaseErr := c.driver.KeyUp(context.Background(), windowsinput.KeyRequest{Key: resolved[index].key}); releaseErr != nil {
					releaseErrors = append(releaseErrors, releaseErr)
				}
			}
			return nil, errors.Join(fmt.Errorf("start key hold lease for %s: %w", item.key, downErr), errors.Join(releaseErrors...))
		}
		evidence = append(evidence, itemEvidence)
	}
	lease := &keyLease{
		id: leaseID, ruleID: ruleID, selection: selection, resolved: resolved,
		evidence: evidence, leaseMS: pkg.Manifest.Gesture.LeaseMS, state: "ACTIVE", generation: 1,
	}
	lease.timer = time.AfterFunc(time.Duration(lease.leaseMS)*time.Millisecond, func() { c.expireLease(leaseID, 1) })
	c.activeLease = lease
	return c.encodeLeaseResult(pkg, "START", lease)
}

func (c *Controller) renewLease(ctx context.Context, pkg *Package, ruleID, selection, leaseID string) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	lease, err := c.requireActiveLease(ruleID, selection, leaseID)
	if err != nil {
		return nil, err
	}
	current, err := c.foreground()
	if err != nil {
		return nil, fmt.Errorf("resolve foreground before key hold renewal: %w", err)
	}
	if !strings.EqualFold(current.ExecutableName, ruleID) {
		return nil, fmt.Errorf("foreground executable is %q, expected owning Rule %q", current.ExecutableName, ruleID)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lease.generation++
	generation := lease.generation
	lease.timer.Stop()
	lease.timer = time.AfterFunc(time.Duration(lease.leaseMS)*time.Millisecond, func() { c.expireLease(leaseID, generation) })
	return c.encodeLeaseResult(pkg, "RENEW", lease)
}

func (c *Controller) stopLease(ctx context.Context, pkg *Package, ruleID, selection, leaseID string) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeLease == nil || c.activeLease.id != leaseID {
		if lease := c.recentReleasedLeases[leaseID]; lease != nil && strings.EqualFold(lease.ruleID, ruleID) && lease.selection == selection {
			if lease.releaseErr != nil {
				return nil, fmt.Errorf("key hold lease %q release failed: %w", leaseID, lease.releaseErr)
			}
			return c.encodeLeaseResult(pkg, "STOP", lease)
		}
		return nil, fmt.Errorf("key hold lease %q is not active", leaseID)
	}
	lease, err := c.requireActiveLease(ruleID, selection, leaseID)
	if err != nil {
		return nil, err
	}
	lease.timer.Stop()
	if err := c.releaseLeaseKeys(ctx, lease); err != nil {
		return nil, fmt.Errorf("stop key hold lease %q: %w", leaseID, err)
	}
	lease.state = "RELEASED"
	lease.releaseReason = "EXPLICIT"
	c.activeLease = nil
	c.recordReleasedLease(lease)
	return c.encodeLeaseResult(pkg, "STOP", lease)
}

func (c *Controller) recordReleasedLease(lease *keyLease) {
	if lease == nil {
		return
	}
	if _, exists := c.recentReleasedLeases[lease.id]; !exists {
		c.releasedLeaseOrder = append(c.releasedLeaseOrder, lease.id)
	}
	c.recentReleasedLeases[lease.id] = lease
	if len(c.releasedLeaseOrder) <= recentReleasedLeaseLimit {
		return
	}
	oldest := c.releasedLeaseOrder[0]
	c.releasedLeaseOrder = c.releasedLeaseOrder[1:]
	delete(c.recentReleasedLeases, oldest)
}

func (c *Controller) requireActiveLease(ruleID, selection, leaseID string) (*keyLease, error) {
	if c.activeLease == nil || c.activeLease.id != leaseID {
		return nil, fmt.Errorf("key hold lease %q is not active", leaseID)
	}
	if !strings.EqualFold(c.activeLease.ruleID, ruleID) || c.activeLease.selection != selection {
		return nil, fmt.Errorf("key hold lease %q ownership does not match this Action", leaseID)
	}
	return c.activeLease, nil
}

func (c *Controller) expireLease(leaseID string, generation uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeLease == nil || c.activeLease.id != leaseID || c.activeLease.generation != generation {
		return
	}
	lease := c.activeLease
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	err := c.releaseLeaseKeys(ctx, lease)
	cancel()
	lease.state = "RELEASED"
	lease.releaseReason = "EXPIRED"
	lease.releaseErr = err
	c.activeLease = nil
	c.recordReleasedLease(lease)
}

func (c *Controller) encodeLeaseResult(pkg *Package, operation string, lease *keyLease) (json.RawMessage, error) {
	result := map[string]any{
		"schemaVersion": int64(1), "operation": operation, "selection": lease.selection,
		"bindingSource": pkg.Manifest.BindingSource.Type, "backend": lease.evidence[0].Backend, "leaseId": lease.id,
		"leaseMs": int64(lease.leaseMS), "leaseState": lease.state,
		"releaseReason": nil,
	}
	if lease.releaseReason != "" {
		result["releaseReason"] = lease.releaseReason
	}
	if len(lease.resolved) == 1 {
		result["key"] = lease.resolved[0].key
		result["scanCode"] = int64(lease.evidence[0].ScanCode)
		result["extended"] = lease.evidence[0].Extended
		if lease.resolved[0].control != "" {
			result["control"] = lease.resolved[0].control
		}
	} else {
		controls := make([]any, len(lease.resolved))
		keys := make([]any, len(lease.resolved))
		scanCodes := make([]any, len(lease.resolved))
		extended := make([]any, len(lease.resolved))
		for index := range lease.resolved {
			controls[index] = lease.resolved[index].control
			keys[index] = lease.resolved[index].key
			scanCodes[index] = int64(lease.evidence[index].ScanCode)
			extended[index] = lease.evidence[index].Extended
		}
		result["controls"] = controls
		result["keys"] = keys
		result["scanCodes"] = scanCodes
		result["extendedKeys"] = extended
	}
	lease.resolved[0].addEvidence(result)
	if err := pkg.ValidateOutput(result); err != nil {
		return nil, fmt.Errorf("validate key hold Action output: %w", err)
	}
	return json.Marshal(result)
}

func (c *Controller) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeLease == nil {
		return nil
	}
	lease := c.activeLease
	lease.timer.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := c.releaseLeaseKeys(ctx, lease)
	c.activeLease = nil
	return err
}

func (c *Controller) releaseLeaseKeys(ctx context.Context, lease *keyLease) error {
	var releaseErrors []error
	for index := len(lease.resolved) - 1; index >= 0; index-- {
		if _, err := c.driver.KeyUp(ctx, windowsinput.KeyRequest{Key: lease.resolved[index].key}); err != nil {
			releaseErrors = append(releaseErrors, fmt.Errorf("release %s: %w", lease.resolved[index].key, err))
		}
	}
	return errors.Join(releaseErrors...)
}

func newLeaseID() (string, error) {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate key hold lease ID: %w", err)
	}
	return "key_" + hex.EncodeToString(buffer), nil
}

func resolveHoldMS(gesture Gesture, inputs map[string]any) (uint32, error) {
	if gesture.HoldMSInputField == "" {
		return gesture.HoldMS, nil
	}
	value, ok := inputs[gesture.HoldMSInputField]
	if !ok {
		return gesture.HoldMS, nil
	}
	var hold int64
	switch typed := value.(type) {
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) || math.Trunc(typed) != typed {
			return 0, fmt.Errorf("input Action hold field %q must be an integer", gesture.HoldMSInputField)
		}
		hold = int64(typed)
	case int:
		hold = int64(typed)
	case int64:
		hold = typed
	case json.Number:
		parsed, err := typed.Int64()
		if err != nil {
			return 0, fmt.Errorf("input Action hold field %q must be an integer", gesture.HoldMSInputField)
		}
		hold = parsed
	default:
		return 0, fmt.Errorf("input Action hold field %q must be an integer", gesture.HoldMSInputField)
	}
	if hold < int64(gesture.MinHoldMS) || hold > int64(gesture.MaxHoldMS) {
		return 0, fmt.Errorf("input Action hold field %q must be from %d through %d", gesture.HoldMSInputField, gesture.MinHoldMS, gesture.MaxHoldMS)
	}
	return uint32(hold), nil
}

func selectBinding(selector Selector, inputs map[string]any) (string, error) {
	if selector.Constant != "" {
		return selector.Constant, nil
	}
	value, ok := inputs[selector.InputField]
	if !ok {
		return "", fmt.Errorf("input Action selector field %q is missing", selector.InputField)
	}
	switch typed := value.(type) {
	case string:
		return typed, nil
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) || math.Trunc(typed) != typed {
			return "", fmt.Errorf("input Action selector field %q must be an integer or string", selector.InputField)
		}
		return fmt.Sprintf("%.0f", typed), nil
	case int:
		return fmt.Sprintf("%d", typed), nil
	case int64:
		return fmt.Sprintf("%d", typed), nil
	case json.Number:
		integer, err := typed.Int64()
		if err != nil {
			return "", fmt.Errorf("input Action selector field %q must be an integer or string", selector.InputField)
		}
		return fmt.Sprintf("%d", integer), nil
	default:
		return "", fmt.Errorf("input Action selector field %q has unsupported type", selector.InputField)
	}
}

func sameForeground(left, right foreground.Info) bool {
	return left.ProcessID == right.ProcessID && strings.EqualFold(left.ExecutableName, right.ExecutableName) &&
		strings.EqualFold(filepath.Clean(left.ExecutablePath), filepath.Clean(right.ExecutablePath))
}

// WithIdleKeyboard prevents a guarded pointer operation from racing a
// key press, clipboard copy or lease. The caller already holds the pointer lock.
func (c *Controller) WithIdleKeyboard(run func() error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeLease != nil {
		return errors.New("guarded pointer input conflicts with active key lease")
	}
	return run()
}
