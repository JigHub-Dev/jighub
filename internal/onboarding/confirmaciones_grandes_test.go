package onboarding

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/store"
)

// sinBase deja anotar en la bitácora sin base de datos: es lo único que se le pide aquí.
type sinBase struct{ store.DBTX }

func (sinBase) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}

// Cuando se relacionan las confirmaciones, jig ya tiene el proyecto: una historia cuya lista no cabe en lo que se guarda de git se
// queda sin enlaces, no deja la importación a medias para siempre. Los correos largos hacen que baste con pocas confirmaciones.
func TestHistoriaEnormeSinEnlaces(t *testing.T) {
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

	s := &Service{Q: store.New(sinBase{})} // sin JD: no llega a preguntarle nada a jig
	out, err := s.sourceCommits(context.Background(), store.ProjectImport{History: true}, dir, "main")
	if err != nil || out != nil {
		t.Fatalf("debía seguir sin enlaces: %d, %v", len(out), err)
	}
}
