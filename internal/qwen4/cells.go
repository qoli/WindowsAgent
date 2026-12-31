package qwen4

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
)

// CellIdentity identifies the fixed-size secondary vision worker. Both
// vision workers use the same weights and serialized language session.
func (p *Plan) CellIdentity() Identity {
	id := p.identity
	id.Width, id.Height = 96, 96
	id.PrefixTokens += 9 - id.ImageTokens
	id.ImageTokens = 9
	id.Configuration = fmt.Sprintf("%x", sha256.Sum256([]byte("cell96:"+id.Configuration)))
	return id
}

func (p *Plan) StartWithCells(ctx context.Context, stderr io.Writer) (*Native, error) {
	n, err := p.Start(ctx, stderr)
	if err != nil {
		return nil, err
	}
	cp := *p
	cp.identity = p.CellIdentity()
	cp.vision.args = append([]string{"96", "96"}, p.vision.args[2:]...)
	t := *p.tokenizer
	t.prefix = append([]int(nil), t.prefix[:len(t.prefix)-p.identity.ImageTokens-1]...)
	for range cp.identity.ImageTokens {
		t.prefix = append(t.prefix, imagePad)
	}
	t.prefix = append(t.prefix, endVision)
	cp.tokenizer = &t
	cell := &Native{plan: &cp, language: n.language, pipe: n.pipe, features: make([]byte, 20+cp.identity.ImageTokens*2048*4)}
	n.cell = cell
	cell.vision, err = launchVision(cp.vision, stderr)
	if err == nil {
		err = cell.vision.ready(ctx, func() error {
			line, e := cell.vision.line()
			if e != nil {
				return e
			}
			if line != "Q4V1 96 96 BF16 2048" {
				return ErrVision
			}
			return nil
		})
	}
	if err != nil {
		n.Close()
		return nil, err
	}
	return n, nil
}
