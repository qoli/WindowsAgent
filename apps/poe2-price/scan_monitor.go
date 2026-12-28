package main

import (
	"context"
	"log"
	"time"
)

// The window thread calls check, poll and consume. Only the read-only HTTP
// probe and the wake notification run on a worker.
type scanMonitor struct {
	scanGate
	reader     *snapshotReader
	ctx        context.Context
	result     chan scanPoll
	wake       func()
	transition func(string)
	busy       bool
	warming    context.CancelFunc
	warmDone   <-chan struct{}
}

func (s *scanMonitor) stopWarming() {
	if s.warming != nil {
		s.warming()
		s.warming = nil
		s.warmDone = nil
	}
}

func (s *scanMonitor) observe(p scanPoll) string {
	before, wasDegraded := s.id, s.degraded
	ending := s.update(time.Now(), p)
	if s.degraded != wasDegraded {
		if s.degraded {
			if p.err == nil {
				log.Print("snapshot signal expired")
			} else {
				log.Printf("snapshot signal unavailable: %v", p.err)
			}
		} else {
			log.Print("snapshot signal restored")
		}
	}
	if before == s.id {
		return ending
	}
	if s.id == "" {
		log.Printf("snapshot quiet ended %s signalUnavailable=%t", before, s.degraded)
	} else {
		s.stopWarming()
		log.Printf("snapshot quiet started %s", s.id)
	}
	s.transition(s.id)
	return ending
}

func (s *scanMonitor) consume() {
	select {
	case p := <-s.result:
		s.busy = false
		s.observe(p)
	default:
	}
}

func (s *scanMonitor) poll(active bool) {
	// A saturated Windows message queue may drop the worker notification.
	// Its buffered response is still available at the next timer tick.
	s.consume()
	if s.id != "" && !time.Now().Before(s.expires) {
		s.observe(scanPoll{ticket: s.issue(), err: errInvocation})
	}
	select {
	case <-s.warmDone:
		s.warming = nil
		s.warmDone = nil
	default:
	}
	if s.reader == nil || s.busy || !active && s.id == "" && s.warming == nil {
		return
	}
	s.busy = true
	ticket := s.issue()
	go func() {
		p := s.reader.check(s.ctx, ticket)
		select {
		case <-s.ctx.Done():
		case s.result <- p:
			s.wake()
		}
	}()
}

// Check at admission too, so the first copy cannot slip through between
// status ticks. No clipboard lock is held during a loopback request.
func (s *scanMonitor) check() string {
	if s.reader == nil {
		return ""
	}
	return s.observe(s.reader.check(s.ctx, s.issue()))
}

// An active scan already has a periodic observer. Check at the boundary of
// every other notification, including the first one after a long pause.
func (s *scanMonitor) copySource() string {
	if s.id != "" && time.Now().Before(s.expires) {
		return s.id
	}
	ending := s.check()
	return s.classify("", ending)
}
