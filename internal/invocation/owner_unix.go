//go:build unix

package invocation

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func acquireOwner(key string) (func() error, error) {
	// Keep the inode stable across owners. Closing the descriptor releases the lock.
	f, err := os.OpenFile(filepath.Join(os.TempDir(), "windowsagent-action-"+key+".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, ErrJournalOwned
		}
		return nil, err
	}
	return f.Close, nil
}
