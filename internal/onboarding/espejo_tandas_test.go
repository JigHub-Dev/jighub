package onboarding_test

import (
	"context"
	"fmt"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/onboarding"
)

// tandas anota cada `git_push` y, en el que diga cortar, contesta como jig cuando el token caduca.
type tandas struct {
	onboarding.Jigd
	pushes, cortar int
}

func (s *tandas) GitPush(ctx context.Context, project, gitdir, sha, base string) (jigd.GitPushed, error) {
	s.pushes++
	if s.pushes == s.cortar {
		return jigd.GitPushed{}, &jigd.Error{Op: "git_push", Code: "Unauthenticated", Message: "la confirmación " + sha[:12] + " no entró: el token dejó de valer"}
	}
	return s.Jigd.GitPush(ctx, project, gitdir, sha, base)
}

// Una historia larga entra por tandas, cada una con su `git_push`; si una se corta, lo que entró queda anotado y la corrida
// siguiente trae el resto sin tomarlo por una divergencia.
func TestEspejoEntraPorTandas(t *testing.T) {
	m := mirrorOver(buildEnv(t)) // sin t.Parallel: cambia el tamaño de la tanda
	defer onboarding.SetMirrorBatch(2)()
	gs := serveGit(t, m.linearRepo(), "")
	m.importProject(gs.URL + "/demo.git")
	base := len(m.records())
	mir := m.enable(gs.URL+"/demo.git", "")
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	spy := &tandas{Jigd: m.svc.JD, cortar: 2}
	m.svc.JD = spy
	for i := range 5 {
		m.upstream(fmt.Sprintf("f%d.txt", i), "x\n", fmt.Sprintf("agrega %d", i))
	}
	if err := m.run(mir.ID, false); err == nil {
		t.Fatal("la corrida cortada debía pedir un reintento")
	}
	got := m.mirror(mir.ID)
	if got.Status != onboarding.MirrorActive || got.LastTx != int64(base+2) || len(m.records()) != base+2 {
		t.Fatalf("tras el corte: %s %s @%d, %d registros", got.Status, got.PauseReason, got.LastTx, len(m.records()))
	}
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	got = m.mirror(mir.ID)
	if got.Status != onboarding.MirrorActive || got.LastTx != int64(base+5) || got.LastHead != m.upstreamHead() || got.LastUpstreamSha != m.upstreamHead() {
		t.Fatalf("tras reintentar: %+v", got)
	}
	// La primera corrida entró una tanda y cortó la segunda; la siguiente, las tres que faltaban en dos.
	if spy.pushes != 4 {
		t.Errorf("git_push: %d", spy.pushes)
	}
	if r := m.lastRun(mir.ID); r.Result != onboarding.RunOK || r.Commits != 3 {
		t.Errorf("corrida: %+v", r)
	}
}
