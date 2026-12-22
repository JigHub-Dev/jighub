package onboarding_test

import (
	"context"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/onboarding"
)

// sinPush es un jigd que no admite `git_push`: lo rechaza al entrar y, si admite es false, también lo dice al preguntarle.
type sinPush struct {
	onboarding.Jigd
	admite bool
	pushes int
}

func (s *sinPush) AcceptsGitPush(context.Context) (bool, error) { return s.admite, nil }

func (s *sinPush) GitPush(context.Context, string, string, string, string) (jigd.GitPushed, error) {
	s.pushes++
	return jigd.GitPushed{}, &jigd.Error{Op: "git_push", Code: "Unsupported", Message: "este servidor no guarda copias de trabajo: usa jig clone y trabaja en tu máquina"}
}

func TestEspejoNoReintentaLoQueJigNoAdmite(t *testing.T) {
	m := newMirrorEnv(t)
	gs := serveGit(t, m.linearRepo(), "")
	m.importProject(gs.URL + "/demo.git")
	mir := m.enable(gs.URL+"/demo.git", "")
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	before := m.mirror(mir.ID)
	m.upstream("a.txt", "a\n", "agrega a")
	m.svc.JD = &sinPush{Jigd: m.svc.JD, admite: true}
	// Ni siquiera en un intento que no es el último se devuelve un error: la cola no lo repite.
	if err := m.run(mir.ID, false); err != nil {
		t.Fatal(err)
	}
	got := m.mirror(mir.ID)
	if got.Status != onboarding.MirrorPaused || got.PauseReason != onboarding.PauseUnsupported || got.Error != onboarding.MirrorNotHere {
		t.Fatalf("debía pausarse: %s %s %q", got.Status, got.PauseReason, got.Error)
	}
	// No entró nada: no se anota como una sincronización.
	if !got.LastSyncedAt.Time.Equal(before.LastSyncedAt.Time) || got.LastTx != before.LastTx {
		t.Errorf("se anotó un avance que no hubo: %v @%d", got.LastSyncedAt.Time, got.LastTx)
	}
}

func TestEspejoNoSeOfreceDondeNoFunciona(t *testing.T) {
	m := newMirrorEnv(t)
	gs := serveGit(t, m.linearRepo(), "")
	m.importProject(gs.URL + "/demo.git")
	libre := m.svc.JD
	cerrado := &sinPush{Jigd: libre}

	m.svc.JD = cerrado
	req := onboarding.MirrorRequest{Project: m.project, URL: gs.URL + "/demo.git", Branch: "main"}
	if _, err := m.svc.EnableMirror(m.ctx, m.caller(m.owner), req); err == nil || err.Error() != onboarding.MirrorNotHere {
		t.Fatalf("activar: %v", err)
	}
	if _, ok, _ := m.svc.MirrorOf(m.ctx, m.project.ID); ok {
		t.Fatal("no debía quedar un espejo")
	}

	// Uno que ya existía se pausa en su primera corrida, sin traer nada del origen.
	m.svc.JD = libre
	mir := m.enable(gs.URL+"/demo.git", "")
	m.svc.JD = cerrado
	if err := m.svc.SyncMirrorNow(m.ctx, m.caller(m.owner), m.project); err == nil || err.Error() != onboarding.MirrorNotHere {
		t.Errorf("traer ahora: %v", err)
	}
	hits := gs.hits.Load()
	if err := m.run(mir.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := m.mirror(mir.ID); got.Status != onboarding.MirrorPaused || got.PauseReason != onboarding.PauseUnsupported || got.Error != onboarding.MirrorNotHere {
		t.Fatalf("la cola debía pausarlo: %s %s %q", got.Status, got.PauseReason, got.Error)
	}
	if gs.hits.Load() != hits || cerrado.pushes != 0 {
		t.Errorf("no debía tocar el origen ni empujar: %d peticiones más, %d push", gs.hits.Load()-hits, cerrado.pushes)
	}
	if err := m.svc.ResumeMirror(m.ctx, m.caller(m.owner), m.project, ""); err == nil || err.Error() != onboarding.MirrorNotHere {
		t.Errorf("reanudar: %v", err)
	}
}
