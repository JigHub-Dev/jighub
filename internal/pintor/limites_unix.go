//go:build unix

package pintor

import (
	"os/exec"
	"syscall"
	"time"
)

// cpuBackstop es el tope de procesador de la vida entera del proceso, por si el vigilante no llegara a correr.
const cpuBackstop = 120 // segundos

func cpuTime() time.Duration {
	var u syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &u) != nil {
		return 0
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

func setCPULimit() {
	_ = syscall.Setrlimit(syscall.RLIMIT_CPU, &syscall.Rlimit{Cur: cpuBackstop, Max: cpuBackstop})
}

// killGroup mata al hijo y a lo que hubiera lanzado.
func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Process.Kill()
	}
}
