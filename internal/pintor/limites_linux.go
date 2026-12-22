package pintor

import (
	"os"
	"os/exec"
	"syscall"
)

// dataBackstop es el tope de memoria que pone el núcleo, holgado sobre el del vigilante.
const dataBackstop = 768 << 20

func limitProcess() {
	setCPULimit()
	_ = syscall.Setrlimit(syscall.RLIMIT_DATA, &syscall.Rlimit{Cur: dataBackstop, Max: dataBackstop})
	// Si falta memoria en la máquina o en el cgroup, muere el pintor y no jighub.
	_ = os.WriteFile("/proc/self/oom_score_adj", []byte("900"), 0)
}

func isolate(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
