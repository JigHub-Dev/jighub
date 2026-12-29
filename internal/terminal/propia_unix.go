//go:build !windows

package terminal

import (
	"os"
	"syscall"
)

// esPropia dice si la carpeta es de quien corre jh.
func esPropia(dir string) bool {
	info, err := os.Stat(dir)
	if err != nil {
		return false
	}
	s, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(s.Uid) == os.Geteuid()
}
