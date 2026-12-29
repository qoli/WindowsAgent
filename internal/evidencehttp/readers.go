package evidencehttp

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencestream"
)

const readerIdle = 30 * time.Second

var errReaderMissing = errors.New("Evidence pull reader not found or expired")
var errReaderBusy = errors.New("Evidence pull already in progress")

// The local Bearer and each verified TLS leaf have distinct reader namespaces.
// No control credential travels to or from the remote listener.
type readerKey struct {
	run, id    string
	peer       [sha256.Size]byte
	connection <-chan struct{}
}

func keyFor(r *http.Request) readerKey {
	key := readerKey{run: r.PathValue("runId"), id: r.PathValue("readerId"), connection: evidencepull.ConnectionDone(r.Context())}
	if r.TLS != nil && len(r.TLS.VerifiedChains) > 0 && len(r.TLS.VerifiedChains[0]) > 0 {
		key.peer = sha256.Sum256(r.TLS.VerifiedChains[0][0].Raw)
	}
	return key
}

type reader struct {
	sub     *evidencestream.Subscription
	expires time.Time
	busy    bool
}

type readers struct {
	mu       sync.Mutex
	entries  map[readerKey]*reader
	encoder  *evidencepull.Encoder
	idle     time.Duration
	inflight chan struct{}
}

func newReaders() (*readers, error) {
	enc, err := evidencepull.NewEncoder()
	if err != nil {
		return nil, err
	}
	return &readers{entries: make(map[readerKey]*reader), encoder: enc, idle: readerIdle, inflight: make(chan struct{}, evidencestream.MaxSubscribers)}, nil
}

func (p *readers) add(key readerKey, sub *evidencestream.Subscription, stopped <-chan struct{}) (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		sub.Close()
		return "", err
	}
	key.id = "evp_" + hex.EncodeToString(id[:])
	v := &reader{sub: sub, expires: time.Now().Add(p.idle)}
	p.mu.Lock()
	p.entries[key] = v
	p.mu.Unlock()
	go p.reap(key, v, stopped)
	return key.id, nil
}

// A reader that goes away without DELETE must release its high-rate demand.
// Even an idle reader is removed immediately when its run closes.
func (p *readers) reap(key readerKey, v *reader, stopped <-chan struct{}) {
	timer := time.NewTimer(p.idle)
	defer timer.Stop()
	defer p.remove(key)
	for {
		select {
		case <-stopped:
			return
		case <-v.sub.Done():
			return
		case <-key.connection:
			return
		case <-timer.C:
			p.mu.Lock()
			left := time.Until(v.expires)
			if v.busy {
				left = p.idle
			}
			p.mu.Unlock()
			if left <= 0 {
				return
			}
			timer.Reset(left)
		}
	}
}

func (p *readers) remove(key readerKey) bool {
	p.mu.Lock()
	v := p.entries[key]
	delete(p.entries, key)
	p.mu.Unlock()
	if v == nil {
		return false
	}
	v.sub.Close()
	return true
}

func (p *readers) acquire(key readerKey) (*reader, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	v := p.entries[key]
	if v == nil {
		return nil, errReaderMissing
	}
	if v.busy {
		return nil, errReaderBusy
	}
	if !time.Now().Before(v.expires) {
		delete(p.entries, key)
		v.sub.Close()
		return nil, errReaderMissing
	}
	// A DELETE followed by an immediate reattach must not bypass the
	// bound on in-flight compression and writes.
	select {
	case p.inflight <- struct{}{}:
	default:
		return nil, evidencestream.ErrFull
	}
	v.busy = true
	return v, nil
}

func (p *readers) release(v *reader) {
	p.mu.Lock()
	defer p.mu.Unlock()
	v.expires = time.Now().Add(p.idle)
	v.busy = false
	<-p.inflight
}
