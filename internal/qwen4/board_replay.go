//go:build boardreplay

package qwen4

import (
	"context"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
)

// Offline inference fixture only. No host, reader, input or proof source.
type replayFeed struct{ frames []*evidencereader.Sample }

func (f *replayFeed) Latest(ctx context.Context, after uint64) (*evidencereader.Sample, error) {
	for _, p := range f.frames {
		if p.Sequence > after {
			return p, ctx.Err()
		}
	}
	return nil, ErrNoFrame
}
func (*replayFeed) Refresh(context.Context, uint64) (*evidencereader.Sample, error) {
	return nil, ErrReplay
}
func (*replayFeed) Stats() evidencereader.FeedStats { return evidencereader.FeedStats{} }
func (*replayFeed) Stop() error                     { return nil }
func (*replayFeed) Err() error                      { return nil }
func (*replayFeed) Barrier() error                  { return nil }
func (n *Native) BoardReplay(frames []*evidencereader.Sample) (*Stream, error) {
	if !n.claimed.CompareAndSwap(false, true) {
		return nil, ErrBusy
	}
	s, err := newSession(&Source{}, n)
	if err != nil {
		return nil, err
	}
	return &Stream{session: s, feed: &replayFeed{frames}}, nil
}
