// Package realtime runs the model-owned Realtime Action protocol. Only
// the selected model can read the screen, select an operation and report completion.
// The host can decline a proposal, but cannot edit or replace one.
package realtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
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
	ActPrompt       string `json:"actPrompt,omitempty"`
	LocatePrompt    string `json:"locatePrompt,omitempty"`
	Guide           string `json:"guide"`
	Condition       string `json:"condition"`
}

type Operation string

const (
	Move    Operation = "MOVE"
	Click   Operation = "CLICK"
	Drag    Operation = "DRAG"
	Right   Operation = "RIGHT"
	Press   Operation = "PRESS"
	Chord   Operation = "CHORD"
	Hold    Operation = "HOLD"
	Text    Operation = "TEXT"
	Wait    Operation = "WAIT"
	Done    Operation = "DONE"
	Handoff Operation = "HANDOFF"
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

type Decision struct {
	TargetTool      string    `json:"targetTool,omitempty"`
	DestinationTool string    `json:"destinationTool,omitempty"`
	Reason          string    `json:"reason,omitempty"`
	Destination     string    `json:"destination,omitempty"`
	Op              Operation `json:"op"`
	Target          string    `json:"target,omitempty"`
	ModifiedInput
	KeyInput
}

func parseDecision(text string) (Decision, error) {
	return parseCommand(text, false)
}

func parseCommand(text string, debugDone bool) (Decision, error) {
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
	if ok && Operation(op).Keyboard() {
		return parseKeyboard(Operation(op), what)
	}
	d := Decision{Op: Operation(op)}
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
	if coordinateTarget.MatchString(target) || coordinateTarget.MatchString(d.Destination) {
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
	return validateText(t.Guide, t.Goal, t.Condition, t.StabilityPrompt, t.ObservePrompt, t.DecidePrompt, t.ActPrompt, t.LocatePrompt)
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
	if t.ObservePrompt != "" {
		return "Goal: " + t.Goal + "\n\n" + t.ObservePrompt
	}
	// Older episodes embedded the visual question in the guide's first line.
	question, _, _ := strings.Cut(t.Guide, "\n")
	return "Use ONLY this latest screenshot. " + strings.TrimSpace(question)
}

func (s *Session) decisionPrompt(read string) (string, error) {
	return s.renderDecisionPrompt(read, false)
}

const pointerTargetPolicy = "\nLocate sees only the screenshot and one target description at a time." + targetDescriptionPolicy

const targetDescriptionPolicy = " Describe each pointer target in a short, self-contained phrase. Keep its exact label or object name." +
	" Include its color, rough screen position and relation to a nearby landmark when visible. No coordinates."

func (s *Session) renderDecisionPrompt(read string, debugDone bool) (string, error) {
	p, err := s.buildDecisionPrompt(read, debugDone)
	return p.String(), err
}

func (s *Session) buildDecisionPrompt(read string, debugDone bool) (qwen4.DecisionPrompt, error) {
	scope := s.scope
	if s.observeOnly {
		scope = Scope{}
	}
	var system, prefix, current string
	direct := s.mode == Direct
	if direct || s.task.ObservePrompt != "" {
		guidance := s.task.DecidePrompt
		if direct {
			system = actSystem(scope, s.locators)
			guidance = s.task.ActPrompt
		} else {
			system = decisionSystem(s.locators)
		}
		keyboard := scope.Keyboard != nil || direct && scope.Desktop
		if keyboard && slices.Contains(scope.Operations, Text) {
			system += "\n輸入文字用 text 欄位放完整字串，格式為 {\"action\":\"text\",\"text\":\"…\"}，不帶 target。"
		}
		if keyboard && slices.Contains(scope.Operations, Press) {
			system += "\n短按單鍵用 keys 陣列，格式為 {\"action\":\"press\",\"keys\":[\"Key_…\"]}，填入一個可用鍵名，不帶 target。"
		}
		if direct && slices.Contains(scope.Operations, Chord) {
			system += "\n組合鍵用 chord，keys 陣列填入 2 至 8 個不同的 Key_* 鍵名。"
		}
		if direct && slices.Contains(scope.Operations, Hold) {
			system += fmt.Sprintf("\n按住用 hold，keys 陣列填 1 至 8 個不同的 Key_* 鍵名，holdMs 填 1 至 %d 的整數。", maxHoldMS)
		}
		if debugDone {
			system += "\n完成時在 reason 說明可見的完成證據。"
		}
		if direct && len(scope.Operations) == 0 {
			system += "\n本輪只可選 wait、handoff 或 done。"
		} else if direct || !scope.Desktop {
			grants, _ := json.Marshal(scope)
			system += "\n可用操作為 wait、handoff、done 和以下授權範圍內的動作：" + string(grants)
			if r := scope.Region; r != nil {
				system += normalizedBounds(*r, s.frameWidth, s.frameHeight)
			}
		}
		prefix = "目標：" + s.task.Goal + "\n\n指南：\n" + s.task.Guide + "\n\n完成條件：" + s.task.Condition + "\n\n"
		if guidance != "" {
			prefix += "決策指引：\n" + guidance + "\n\n"
		}
		if s.feedback != "" {
			current = "Last attempt: " + s.feedback + "\n"
		}
		if direct {
			current += "當前畫面如下。"
		} else {
			current += "Observe：\n" + read
		}
	} else {
		instructions := scope.inputPolicy(debugDone)
		instructions += "\nHANDOFF may include a brief reason."
		if scope.hasPointer() {
			if !s.locators.VLMOnly() {
				instructions += s.locators.Policy()
			} else if s.task.LocatePrompt == "" {
				instructions += pointerTargetPolicy
			} else {
				instructions += "\nLocate receives one target description at a time with the screenshot and location guidance." + targetDescriptionPolicy
			}
		}
		if r := scope.Region; r != nil {
			instructions += normalizedBounds(*r, s.frameWidth, s.frameHeight)
		}
		prefix = instructions + "\nGoal: " + s.task.Goal
		guideHeading := "\nGuide:\n"
		if read != "" && strings.Contains(s.task.Guide, "\n") {
			guideHeading = "\nGuide (the first line was already answered in LATEST SCREEN NOW, reply with one command):\n"
		}
		prefix += guideHeading + s.task.Guide
		if s.task.DecidePrompt != "" {
			prefix += "\nDecision guidance:\n" + s.task.DecidePrompt
		}
		prefix += "\nCompletion condition for DONE: " + s.task.Condition

		if s.feedback != "" {
			current = "Last attempt: " + s.feedback + "\n"
		}
		if read != "" {
			current += "LATEST SCREEN NOW: " + strconv.Quote(read)
		}
	}
	// When the stream reports a capacity limit, trim the oldest context
	// first. Preserve the guide and latest reading.
	fits := func(p qwen4.DecisionPrompt) bool {
		if model, ok := s.stream.(interface {
			FitsDecision(qwen4.DecisionPrompt, int) bool
		}); ok {
			return model.FitsDecision(p, s.outputLimit(s.mode.DecisionStage()))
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
		if system == "" || i < len(s.history) || j < len(s.priorInputs) {
			text.WriteString("\nEarlier turns across windows, oldest first. Receipts confirm only delivery: \n")
		}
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
		if direct {
			tail = "\n依當前畫面選擇一個動作，回答完整的 JSON 物件。"
		} else if system != "" {
			tail = "\n根據畫面、指南和 Observe 的候選行動，現在應該做哪一步？"
		} else if read != "" {
			if i < len(s.history) {
				tail = "\nMost recent command in the history: " + string(s.history[len(s.history)-1].Op) + "."
			} else if len(s.history) == 0 && len(s.priorInputs) == 0 {
				tail = "\nNo earlier turns."
			}
			tail += "\nApply the guide to the latest screen and the most recent turn. Check the completion condition before DONE. Return one command."
		}
		return qwen4.DecisionPrompt{System: system, Prefix: text.String(), Current: current, AfterImage: tail}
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
