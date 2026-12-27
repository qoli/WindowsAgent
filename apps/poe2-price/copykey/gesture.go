package main

import "time"

// A single tap is only committed after its double-tap window. A hold on
// either press takes precedence and fires while the button is still down.
const (
	doubleWindow  = 250 * time.Millisecond
	holdThreshold = 420 * time.Millisecond
)

type gesture uint8

const (
	idle gesture = iota
	copyItem
	readTooltip
	dismiss
)

type f8Press struct {
	downAt     time.Time
	releasedAt time.Time
	second     bool
}

func (p *f8Press) pending() bool { return !p.downAt.IsZero() || !p.releasedAt.IsZero() }

// RegisterHotKey uses MOD_NOREPEAT. A second key-down therefore proves
// the first key was released, even if Steam Input pulsed between timer ticks.
func (p *f8Press) press(now time.Time) gesture {
	var prior gesture
	if !p.downAt.IsZero() {
		prior = p.sample(now, false)
	}
	second := !p.releasedAt.IsZero() && now.Sub(p.releasedAt) <= doubleWindow
	if !second && !p.releasedAt.IsZero() {
		prior = copyItem
	}
	*p = f8Press{downAt: now, second: second}
	return prior
}

func (p *f8Press) sample(now time.Time, down bool) gesture {
	if !p.downAt.IsZero() {
		switch {
		case now.Sub(p.downAt) >= holdThreshold:
			*p = f8Press{}
			return dismiss
		case down:
			return idle
		case p.second:
			*p = f8Press{}
			return readTooltip
		default:
			*p = f8Press{releasedAt: now}
		}
	} else if !p.releasedAt.IsZero() && !down && now.Sub(p.releasedAt) > doubleWindow {
		*p = f8Press{}
		return copyItem
	}
	return idle
}
