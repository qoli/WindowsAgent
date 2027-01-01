package devicesocket

import (
	"time"

	"github.com/qoli/WindowsAgent/internal/pointermotion"
	"github.com/qoli/WindowsAgent/internal/realtime"
)

// Each phase starts at t=0. Microseconds keep fractional drag steps without
// requiring a device-specific clock epoch or a copy of the motion equations.
type sample [3]int // elapsed microseconds, native x, native y

func (q *command) plan(c realtime.Call, prev *preflight) error {
	inside := func(p realtime.Point) bool { return p.X >= 0 && p.Y >= 0 && p.X < prev.width && p.Y < prev.height }
	if !inside(c.Point) {
		return realtime.ErrVeto
	}
	if c.Op == realtime.Drag {
		if !inside(c.To) || c.DurationMS < 32 || c.DurationMS > 2000 {
			return realtime.ErrVeto
		}
	} else if c.DurationMS != 0 || c.SpringDrag || c.To != (realtime.Point{}) {
		return realtime.ErrReceipt
	}

	x, y := prev.cursor[0], prev.cursor[1]
	tx, ty := c.Point.X, c.Point.Y
	q.From = &[2]int{tx, ty}
	q.Approach = []sample{{0, x, y}}
	travel := pointermotion.ApproachDuration(tx-x, ty-y, prev.width, prev.height)
	for elapsed := time.Duration(0); elapsed < travel; {
		elapsed = min(travel, elapsed+pointermotion.ApproachCadence)
		px, py := pointermotion.SpringPoint(x, y, tx, ty, float64(elapsed)/float64(travel))
		last := q.Approach[len(q.Approach)-1]
		if px != last[1] || py != last[2] {
			q.Approach = append(q.Approach, sample{int(elapsed.Microseconds()), px, py})
		}
		if px == tx && py == ty {
			break
		}
	}
	if c.Op == realtime.Move {
		return nil
	}
	q.PressDelayMS = int(pointermotion.PressDelay.Milliseconds())
	if c.Op != realtime.Drag {
		q.ReleaseDelayMS = realtime.PointerHoldMS
		return nil
	}

	q.To = &[2]int{c.To.X, c.To.Y}
	duration := time.Duration(c.DurationMS) * time.Millisecond
	steps := pointermotion.DragSteps(duration)
	q.Drag = make([]sample, steps+1)
	q.Drag[0] = sample{0, tx, ty}
	for i := 1; i <= steps; i++ {
		elapsed := duration * time.Duration(i) / time.Duration(steps)
		px, py := pointermotion.DragStep(tx, ty, c.To.X, c.To.Y, i, steps, c.SpringDrag)
		q.Drag[i] = sample{int(elapsed.Microseconds()), px, py}
	}
	q.ReleaseDelayMS = int(pointermotion.DragDwell.Milliseconds())
	return nil
}
