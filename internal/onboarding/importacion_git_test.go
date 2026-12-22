package onboarding

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/store"
)

// Con una función apagada ninguna de sus entradas llega a la base ni a git: el servicio no tiene ni una ni otra y aun así contesta.
func TestImportarDesdeGitApagado(t *testing.T) {
	s := &Service{GitImportOff: true}
	ctx, c, id := context.Background(), accounts.Caller{}, uuid.New()
	_, start := s.StartImport(ctx, c, ImportRequest{URL: "https://github.com/a/b"})
	_, resume := s.Resume(ctx, c, id, "")
	for name, err := range map[string]error{"importar": start, "reanudar": resume, "lanzar": s.LaunchImport(ctx, c, id)} {
		if err == nil || err.Error() != GitImportSoon {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestEspejosApagados(t *testing.T) {
	s := &Service{GitMirrorOff: true}
	ctx, c, id := context.Background(), accounts.Caller{}, uuid.New()
	_, enable := s.EnableMirror(ctx, c, MirrorRequest{})
	for name, err := range map[string]error{
		"activar": enable, "traer": s.SyncMirrorNow(ctx, c, store.Project{}), "reanudar": s.ResumeMirror(ctx, c, store.Project{}, ""),
	} {
		if err == nil || err.Error() != GitMirrorSoon {
			t.Errorf("%s: %v", name, err)
		}
	}
	if ids, err := s.DueMirrors(ctx); err != nil || len(ids) != 0 {
		t.Errorf("espejos programados: %v %v", ids, err)
	}
	if err := s.RunMirror(ctx, id, true, false); err != nil {
		t.Errorf("corrida de espejo: %v", err)
	}
}

// Cada interruptor cierra solo lo suyo.
func TestInterruptoresDeGitPorSeparado(t *testing.T) {
	if err := (&Service{GitMirrorOff: true}).gitImport(); err != nil {
		t.Errorf("apagar los espejos no apaga importar: %v", err)
	}
	if err := (&Service{GitImportOff: true}).gitMirror(); err != nil {
		t.Errorf("apagar importar no apaga los espejos: %v", err)
	}
}
