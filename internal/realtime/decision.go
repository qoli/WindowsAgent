// Package realtime runs the model-owned Realtime Action protocol. Only
// the selected model can read the screen, select an operation and report completion.
// The host can decline a proposal, but cannot edit or replace one.
package realtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/qwen4"
)

var (
	ErrTask       = errors.New("REALTIME_INVALID_TASK")
	ErrFrame      = errors.New("REALTIME_FRAME_MISMATCH")
	ErrOutput     = errors.New("REALTIME_INVALID_DECISION")
	ErrPoint      = errors.New("REALTIME_INVALID_POINT")
	ErrPending    = errors.New("REALTIME_PENDING_CALL")
	ErrClosed     = errors.New("REALTIME_CLOSED")
	ErrSuperseded = errors.New("REALTIME_SUPERSEDED")
)

type Task struct {
	Goal            string `json:"goal"`
	StabilityPrompt string `json:"stabilityPrompt,omitempty"`
	ObservePrompt   string `json:"observePrompt,omitempty"`
	DecidePrompt    string `json:"decidePrompt,omitempty"`
	LocatePrompt    string `json:"locatePrompt,omitempty"`
	Guide           string `json:"guide"`
	Condition       string `json:"condition"`
}

type Operation string

const (
	Move      Operation = "MOVE"
	Click     Operation = "CLICK"
	Drag      Operation = "DRAG"
	Right     Operation = "RIGHT"
	Press     Operation = "PRESS"
	Chord     Operation = "CHORD"
	Hold      Operation = "HOLD"
	Text      Operation = "TEXT"
	NextStage Operation = "NEXT"
	Wait      Operation = "WAIT"
	Done      Operation = "DONE"
	Handoff   Operation = "HANDOFF"
)

func (o Operation) Pointer() bool {
	return o == Move || o == Drag || o == Click || o == Right
}
func (o Operation) Keyboard() bool { return o == Press || o == Chord || o == Hold || o == Text }
func (o Operation) input() bool    { return o.Pointer() || o.Keyboard() }

func (o Operation) point(p Point) *Point {
	if o.Pointer() {
		return &p
	}
	return nil
}

type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

func (o Operation) destination(p Point) *Point {
	if o == Drag {
		return &p
	}
	return nil
}

type Progress struct {
	Current   string `json:"current"`
	Completed string `json:"completed"`
}

type Decision struct {
	Detail      bool      `json:"detail,omitempty"`
	Reason      string    `json:"reason,omitempty"`
	Progress    *Progress `json:"progress,omitempty"`
	Destination string    `json:"destination,omitempty"`
	Op          Operation `json:"op"`
	Target      string    `json:"target,omitempty"`
	ModifiedInput
	KeyInput
}

func parseDecision(text string) (Decision, error) {
	return parseModelCommand(text, false)
}

func parseModelCommand(text string, experimental bool) (Decision, error) {
	return parseCommand(text, experimental, false)
}

func parseCommand(text string, experimental, debugDone bool) (Decision, error) {
	s := strings.TrimSpace(text)
	if !utf8.ValidString(s) || strings.ContainsAny(s, "\r\n\x00\u2028\u2029") {
		return Decision{}, ErrOutput
	}
	op, what, ok := s, "", false
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		op, what, ok = s[:i], s[i+1:], true
	}
	op = strings.ToUpper(op)
	what = strings.TrimLeft(what, " \t")
	detail := op == "DETAIL"
	if detail {
		if !experimental {
			return Decision{}, ErrOutput
		}
		i := strings.IndexAny(what, " \t")
		if i < 0 {
			return Decision{}, ErrOutput
		}
		op, what = strings.ToUpper(what[:i]), strings.TrimSpace(what[i:])
		if !Operation(op).Pointer() {
			return Decision{}, ErrOutput
		}
	}
	if debugDone && Operation(op) == Done {
		if strings.TrimSpace(what) == "" {
			return Decision{}, ErrOutput
		}
		return Decision{Op: Done, Reason: what}, nil
	}
	if !ok {
		switch Operation(op) {
		case Wait, Done, Handoff:
			return Decision{Op: Operation(op)}, nil
		}
	}
	if Operation(op) == Handoff {
		return Decision{Op: Handoff, Reason: what}, nil
	}
	if experimental && Operation(op) == NextStage {
		current, completed, found := strings.Cut(what, "|")
		current, completed = strings.TrimSpace(current), strings.TrimSpace(completed)
		if !found || current == "" || completed == "" || strings.Contains(completed, "|") {
			return Decision{}, ErrOutput
		}
		return Decision{Op: NextStage, Progress: &Progress{current, completed}}, nil
	}
	if ok && Operation(op).Keyboard() {
		return parseKeyboard(Operation(op), what)
	}
	d := Decision{Op: Operation(op), Detail: detail}
	if d.Op.button() != "" && strings.HasPrefix(what, "Key_") {
		if d.ModifiedInput, what, ok = parseClickModifiers(d.Op, what); !ok {
			return Decision{}, ErrOutput
		}
	}
	if d.Op == Drag {
		var end string
		what, end, ok = strings.Cut(what, "|")
		d.Destination = strings.TrimSpace(end)
		if !ok || d.Destination == "" || strings.Contains(end, "|") {
			return Decision{}, ErrOutput
		}
	}
	target := strings.TrimSpace(what)
	if !ok || !Operation(op).Pointer() || target == "" || strings.Contains(what, "|") {
		return Decision{}, ErrOutput
	}
	// Only Locate supplies coordinates. Validate both descriptions before
	// starting either request, including on a modified click.
	if !experimental && (coordinateTarget.MatchString(target) || coordinateTarget.MatchString(d.Destination)) {
		return Decision{}, ErrPoint
	}
	d.Target = target
	return d, nil
}

var coordinateTarget = regexp.MustCompile(`(?i)^(?:(?:AT|CELL)[ \t]+)?[\[(]?[ \t]*[-+0-9.]+[ \t]*[,，][ \t]*[-+0-9.]+[ \t]*[\])]?$`)

var normalized = regexp.MustCompile(`^([0-9]{1,3})[ \t]*,[ \t]*([0-9]{1,3})$`)

// Accept a single normalized pair with optional brackets or parentheses.
// Preserve the stricter, historical benchmark grammar in the replay scorer.
func parsePoint(text string, w, h int) (Point, error) {
	s := strings.TrimSpace(text)
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") || strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	fields := normalized.FindStringSubmatch(strings.Replace(s, "，", ",", 1))
	if fields == nil || w <= 0 || h <= 0 {
		return Point{}, ErrPoint
	}
	x, _ := strconv.Atoi(fields[1])
	y, _ := strconv.Atoi(fields[2])
	return Point{nativeAxis(x, w), nativeAxis(y, h)}, nil
}

const locateMarkup = "[*`]*"

var locatePair = regexp.MustCompile(`[0-9]+[ \t]*[,，][ \t]*[0-9]+`)
var locateConclusion = regexp.MustCompile(
	`(?:^|[\s:：=為是])` + locateMarkup +
		`([\[(]?[ \t]*` + locatePair.String() + `[ \t]*[\])]?)` +
		locateMarkup + `[.。]?$`)

// Locate may explain several candidates before giving its answer. Only
// accept a single concluding pair in the final paragraph. Literal tool
// arguments use parsePoint directly and keep their strict grammar.
func parseLocatePoint(text string, w, h int) (Point, error) {
	if p, err := parsePoint(text, w, h); err == nil {
		return p, nil
	}
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return Point{}, ErrPoint
	}
	s := strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if i := strings.LastIndex(s, "\n\n"); i >= 0 {
		s = s[i+2:]
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, "（", "("), "）", ")")
	match := locateConclusion.FindStringSubmatchIndex(s)
	if match == nil || locatePair.FindStringIndex(s)[0] < match[2] {
		return Point{}, ErrPoint
	}
	return parsePoint(s[match[2]:match[3]], w, h)
}

func nativeAxis(at, size int) int { return ((size-1)*at + 499) / 999 }

// Invert the exact dispatch rounding, including native pixels unreachable by normalized coordinates.
func normalizedBounds(r Rect, w, h int) string {
	first := func(pixel, size int) int {
		return sort.Search(1000, func(i int) bool { return nativeAxis(i, size) >= pixel })
	}
	x0, x1 := first(r.Left, w), first(r.Right, w)
	y0, y1 := first(r.Top, h), first(r.Bottom, h)
	if w < 1 || h < 1 || x0 >= x1 || y0 >= y1 {
		return "\nNo normalized point is inside the authorized region."
	}
	return fmt.Sprintf("\nAuthorized pointer region (normalized 0-999, inclusive): x %d..%d, y %d..%d.", x0, x1-1, y0, y1-1)
}

func (t Task) validate() error {
	if t.Guide == "" || t.Goal == "" || t.Condition == "" {
		return ErrTask
	}
	return validateText(t.Guide, t.Goal, t.Condition, t.StabilityPrompt, t.ObservePrompt, t.DecidePrompt, t.LocatePrompt)
}

// Optional prompt fields are empty only when omitted by the episode loader.
func validateText(fields ...string) error {
	for _, s := range fields {
		if s == "" {
			continue
		}
		if strings.TrimSpace(s) == "" || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
			return ErrTask
		}
	}
	return nil
}

const (
	acknowledged = "acknowledged, effect unverified"
	vetoed       = "blocked, not sent"
	waited       = "waited, no input"
)

type memory struct {
	Decision
	Observed string `json:"observed,omitempty"`
	Receipt  string `json:"receipt"`
}

func (t Task) observePrompt() string {
	const prefix = "Use ONLY this latest screenshot. "
	if t.ObservePrompt != "" {
		return prefix + t.ObservePrompt
	}
	// Older episodes embedded the visual question in the guide's first line.
	question, _, _ := strings.Cut(t.Guide, "\n")
	return prefix + strings.TrimSpace(question)
}

func (s *Session) decisionPrompt(read string, extra ...string) (string, error) {
	return s.renderDecisionPrompt(read, false, extra...)
}

const pointerTargetPolicy = "\nLocate sees only the screenshot and one target description at a time." + targetDescriptionPolicy

const targetDescriptionPolicy = " Describe each pointer target in a short, self-contained phrase. Keep its exact label or object name." +
	" Include its color, rough screen position and relation to a nearby landmark when visible. No coordinates."

func (s *Session) renderDecisionPrompt(read string, debugDone bool, extra ...string) (string, error) {
	p, err := s.buildDecisionPrompt(read, debugDone, extra...)
	return p.String(), err
}

func (s *Session) buildDecisionPrompt(read string, debugDone bool, extra ...string) (qwen4.DecisionPrompt, error) {
	scope := s.scope
	if s.observeOnly {
		scope = Scope{}
	}
	instructions := scope.inputPolicy(debugDone)
	instructions += "\nHANDOFF may include a brief reason."
	if s.experimentalTools && s.progress.Current != "" {
		note, _ := json.Marshal(s.progress)
		instructions += "\nYour latest progress (unverified, check against screen): " + string(note)
	}
	if scope.hasPointer() {
		if s.task.LocatePrompt == "" {
			instructions += pointerTargetPolicy
		} else {
			instructions += "\nLocate receives one target description at a time with the screenshot and location guidance." + targetDescriptionPolicy
		}
	}
	if r := scope.Region; r != nil {
		instructions += normalizedBounds(*r, s.frameWidth, s.frameHeight)
	}
	prefix := instructions + strings.Join(extra, "") + "\nGoal: " + s.task.Goal
	guideHeading := "\nGuide:\n"
	if read != "" && s.task.ObservePrompt == "" && strings.Contains(s.task.Guide, "\n") {
		guideHeading = "\nGuide (the first line was already answered in LATEST SCREEN NOW, reply with one command):\n"
	}
	prefix += guideHeading + s.task.Guide
	if s.task.DecidePrompt != "" {
		prefix += "\nDecision guidance:\n" + s.task.DecidePrompt
	}
	prefix += "\nCompletion condition for DONE: " + s.task.Condition
	current := ""
	if s.feedback != "" {
		current = "Last attempt: " + s.feedback + "\n"
	}
	if read != "" {
		current += "LATEST SCREEN NOW: " + strconv.Quote(read)
	}
	// When the stream reports a capacity limit, trim the oldest context
	// first. Preserve the guide and latest reading.
	fits := func(p qwen4.DecisionPrompt) bool {
		if model, ok := s.stream.(interface {
			FitsDecision(qwen4.DecisionPrompt, int) bool
		}); ok {
			return model.FitsDecision(p, s.outputLimit(Decide))
		}
		return true
	}
	render := func(i, j int) qwen4.DecisionPrompt {
		var text strings.Builder
		text.WriteString(prefix)
		if j < len(s.priorInputs) {
			b, _ := json.Marshal(s.priorInputs[j:])
			text.WriteString("\nEarlier inputs, effect unverified: ")
			text.Write(b)
		}
		text.WriteString("\nEarlier turns across windows, oldest first. Receipts confirm only delivery: \n")
		// A closing array bracket would move with every turn. Leave the
		// newline at the end of each record inside the reusable prefix.
		for _, entry := range s.history[i:] {
			b, _ := json.Marshal(entry)
			text.Write(b)
			text.WriteByte('\n')
		}
		// Re-anchor the question after the visual block without duplicating
		// receipts, readings, targets or literal arguments.
		tail := ""
		if read != "" {
			if i < len(s.history) {
				tail = "\nMost recent command in the history: " + string(s.history[len(s.history)-1].Op) + "."
			} else if len(s.history) == 0 && len(s.priorInputs) == 0 {
				tail = "\nNo earlier turns."
			}
			tail += "\nApply the guide to the latest screen and the most recent turn. Check the completion condition before DONE. Return one command."
		}
		return qwen4.DecisionPrompt{Prefix: text.String(), Current: current, AfterImage: tail}
	}
	n, m := len(s.history), len(s.priorInputs)
	if full := render(0, 0); fits(full) {
		return full, nil
	}
	i := sort.Search(n, func(i int) bool { return fits(render(i, m)) })
	if i > 0 {
		s.archive(s.history[:i])
		s.history = s.history[i:]
		i, m = 0, len(s.priorInputs)
	}
	j := sort.Search(m, func(j int) bool { return fits(render(i, j)) })
	p := render(i, j)
	if !fits(p) {
		return qwen4.DecisionPrompt{}, qwen4.ErrPrompt
	}
	s.priorInputs = s.priorInputs[j:]
	return p, nil
}

func (t Task) locatePrompt(target string) string {
	if t.LocatePrompt == "" {
		return locatePrompt(target)
	}
	return "Location guidance:\n" + t.LocatePrompt + "\n\n" + locatePrompt(target)
}

func locatePrompt(target string) string {
	return "Locate the center of " + target + " in this screenshot. Return just X,Y in normalized coordinates 0 to 999. X increases from left to right, Y from top to bottom. No other text."
}
