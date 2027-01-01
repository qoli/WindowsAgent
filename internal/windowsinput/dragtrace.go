package windowsinput

import "time"

// DragTrace is collected on the input thread and serialized only after the
// operation returns. Offsets use the monotonic clock, anchored to Windows UTC.
type DragTrace struct {
	StartedAt time.Time  `json:"startedAt,omitempty"`
	Steps     []DragStep `json:"steps"`
}

type DragStep struct {
	Event    string        `json:"event"`
	StartUS  int64         `json:"startUs"`
	EndUS    int64         `json:"endUs"`
	Target   *DragTarget   `json:"target,omitempty"`
	OK       bool          `json:"ok"`
	Observed *PointerState `json:"observed,omitempty"`
}

type DragTarget struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Keep diagnostic samples separate from the original required readbacks.
// A diagnostic failure must never suppress button-up or trigger a retry.
type tracedPointer struct {
	pointerDevice
	trace *DragTrace
	start time.Time
}

func tracePointer(dev pointerDevice, trace *DragTrace, duration time.Duration) *tracedPointer {
	trace.Steps = make([]DragStep, 0, 10+2*int(duration/(16*time.Millisecond)))
	start := time.Now()
	trace.StartedAt = start.UTC()
	return &tracedPointer{dev, trace, start}
}

func (d *tracedPointer) begin(event string) DragStep {
	return DragStep{Event: event, StartUS: time.Since(d.start).Microseconds()}
}

func (d *tracedPointer) finish(step DragStep, err error) {
	step.EndUS = time.Since(d.start).Microseconds()
	step.OK = err == nil
	d.trace.Steps = append(d.trace.Steps, step)
}

func (d *tracedPointer) read(event string) (PointerState, error) {
	s := d.begin(event)
	state, err := d.pointerDevice.sample()
	if err == nil {
		s.Observed = &state
	}
	d.finish(s, err)
	return state, err
}

func (d *tracedPointer) sample() (PointerState, error) { return d.read("sample") }

func (d *tracedPointer) move(x, y int) error {
	s := d.begin("move")
	s.Target = &DragTarget{x, y}
	err := d.pointerDevice.move(x, y)
	d.finish(s, err)
	d.read("afterMove")
	return err
}

func (d *tracedPointer) button(right, down bool) error {
	event := "leftDown"
	if !down {
		d.read("beforeRelease")
		event = "leftUp"
	}
	s := d.begin(event)
	err := d.pointerDevice.button(right, down)
	d.finish(s, err)
	if down {
		d.read("afterDown")
	} else {
		d.read("afterRelease")
	}
	return err
}
