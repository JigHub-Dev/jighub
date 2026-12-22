//go:build unix && !linux

package pintor

import (
	"os/exec"
	"syscall"
)

// En macOS (desarrollo) el núcleo no limita la memoria: queda el vigilante.
func limitProcess() { setCPULimit() }

func isolate(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
