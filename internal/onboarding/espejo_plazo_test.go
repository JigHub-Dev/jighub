package onboarding_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
)

// corte es un contexto que termina cuando la prueba dice, con el motivo que diga: el plazo de la cola o el apagado.
type corte struct {
	context.Context
	done   chan struct{}
	motivo error
}

func (c *corte) Done() <-chan struct{} { return c.done }

func (c *corte) Err() error {
	select {
	case <-c.done:
		return c.motivo
	default:
		return nil
	}
}

// pushCortado corta la corrida en mitad de `git_push`.
type pushCortado struct {
	onboarding.Jigd
	corte *corte
}

func (p *pushCortado) GitPush(context.Context, string, string, string, string) (jigd.GitPushed, error) {
	close(p.corte.done)
	return jigd.GitPushed{}, p.corte.motivo
}

func TestEspejoSinPlazoSeAnotaYEspera(t *testing.T) {
	m := newMirrorEnv(t)
	gs := serveGit(t, m.linearRepo(), "")
	m.importProject(gs.URL + "/demo.git")
	mir := m.enable(gs.URL+"/demo.git", "")
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	m.upstream("a.txt", "a\n", "agrega a")
	libre := m.svc.JD
	cortar := func(motivo error) error {
		c := &corte{Context: rls.WithOrg(m.ctx, m.org.ID), done: make(chan struct{}), motivo: motivo}
		m.svc.JD = &pushCortado{Jigd: libre, corte: c}
		return m.svc.RunMirror(c, mir.ID, false, false)
	}

	// Apagado: no se anota nada y la cola lo reintenta.
	before := m.mirror(mir.ID)
	last := m.lastRun(mir.ID)
	if err := cortar(context.Canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("apagado: %v", err)
	}
	if got := m.mirror(mir.ID); got.Error != "" || got.RunningSince.Valid || m.lastRun(mir.ID).ID != last.ID {
		t.Fatalf("el apagado no es un fallo del espejo: %q", got.Error)
	}

	// Plazo agotado, aunque no sea el último intento: queda anotado, espera al intervalo y sigue activo.
	if err := cortar(context.DeadlineExceeded); err != nil {
		t.Fatalf("plazo: %v", err)
	}
	got := m.mirror(mir.ID)
	if got.Status != onboarding.MirrorActive || got.Error == "" || got.RunningSince.Valid || !got.NextRunAt.Time.After(before.NextRunAt.Time) {
		t.Fatalf("debía anotarse y esperar: %s %q %v", got.Status, got.Error, got.NextRunAt.Time)
	}
	if run := m.lastRun(mir.ID); run.ID == last.ID || run.Result != onboarding.RunFailed || run.Message != got.Error {
		t.Errorf("corrida: %s %q", run.Result, run.Message)
	}
}
