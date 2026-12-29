package qwen4

import (
	"context"
	"os"
	"path/filepath"
)

// Strata GENI accepts a path, reads SVE1 through EOF, then closes it.
// A private named pipe preserves this ABI without storing feature files.
type featurePipe struct {
	dir, path string
}

func newFeaturePipe() (*featurePipe, error) {
	dir, err := os.MkdirTemp("/tmp", "wa-q4-")
	if err != nil {
		return nil, err
	}
	p := &featurePipe{dir: dir, path: filepath.Join(dir, "sve")}
	if err = makeFIFO(p.path); err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}

func (p *featurePipe) close() { _ = os.Remove(p.path); _ = os.Remove(p.dir) }

func (p *featurePipe) send(ctx context.Context, data []byte) error {
	return writeFIFO(ctx, p.path, data)
}
