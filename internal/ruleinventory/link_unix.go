//go:build !windows

package ruleinventory

import (
	"os"
	"syscall"
)

func linked(info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }
func singleLink(_ *os.File, info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Nlink == 1
}
