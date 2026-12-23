package onboarding_test

import (
	"context"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/onboarding"
)

// sinPush es un jigd que no admite `git_push`: lo rechaza al entrar.
type sinPush struct{ onboarding.Jigd }

func (s *sinPush) GitPush(context.Context, string, string, string, string) (jigd.GitPushed, error) {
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
	m.svc.JD = &sinPush{Jigd: m.svc.JD}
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
