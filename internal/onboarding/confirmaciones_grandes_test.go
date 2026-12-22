package onboarding

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Una lista de confirmaciones que pasa de lo que se guarda de la salida de git (32 MiB) se lee en flujo y se relaciona entera,
// antes de que jig escriba; los correos que no pueden ser de nadie no se quedan en memoria.
func TestHistoriaEnormeSeLeeEnFlujo(t *testing.T) {
	dir := t.TempDir()
	run := func(stdin string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Stdin = dir, strings.NewReader(stdin)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("", "init", "--bare", "-q")
	var in strings.Builder
	email := strings.Repeat("a", 4000) + "@example.com"
	for range 9000 { // unos 36 MB de lista: más que los 32 que admite Output
		fmt.Fprintf(&in, "commit refs/heads/main\ncommitter a <%s> 1700000000 +0000\ndata 1\nx\n", email)
	}
	run(in.String(), "fast-import", "--quiet")

	h, err := (&Service{}).readHistory(context.Background(), store.ProjectImport{History: true}, dir, "main")
	if err != nil {
		t.Fatal(err)
	}
	if h.skip || h.chain != 9000 || len(h.commits) != 9000 {
		t.Fatalf("leídas %d (de primer padre %d, sin relacionar %v)", len(h.commits), h.chain, h.skip)
	}
	if first := h.commits[0]; first.tx != 1 || first.email != "" {
		t.Fatalf("primera: @%d, correo de %d bytes", first.tx, len(first.email))
	}
}
