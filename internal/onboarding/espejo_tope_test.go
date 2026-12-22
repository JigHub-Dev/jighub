package onboarding_test

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/onboarding"
	"jighub/internal/store"
)

// espacioFijo es un tope de espacio con free bytes libres.
type espacioFijo struct{ free int64 }

func (e espacioFijo) CheckRoom(context.Context, uuid.UUID, int64) error       { return nil }
func (e espacioFijo) ProjectAdded(context.Context, store.Project)             {}
func (e espacioFijo) Hold(context.Context, uuid.UUID, uuid.UUID, int64) error { return nil }
func (e espacioFijo) HoldFor(context.Context, uuid.UUID, uuid.UUID, int64, time.Duration) error {
	return nil
}
func (e espacioFijo) Unhold(context.Context, uuid.UUID) error { return nil }
func (e espacioFijo) Rebalance(context.Context, uuid.UUID)    {}
func (e espacioFijo) Free(context.Context, uuid.UUID) (int64, bool, error) {
	return e.free, true, nil
}
func (e espacioFijo) Explain(context.Context, uuid.UUID, uuid.UUID, int64) string { return "" }
func (e espacioFijo) ExpectCopy(context.Context, store.Project) (store.DeletedBackup, bool, error) {
	return store.DeletedBackup{ID: uuid.New()}, true, nil
}
func (e espacioFijo) ConfirmCopy(context.Context, store.DeletedBackup, int64, int64) error {
	return nil
}
func (e espacioFijo) DropCopy(context.Context, uuid.UUID) error { return nil }

// Un origen que crece por encima del tope, de la instalación o del hueco del dueño, después de activar el espejo no llena el
// disco: la bajada se corta, el clon se borra y el espejo queda pausado.
func TestEspejoQueSePasaNoDejaElClon(t *testing.T) {
	for reason, ajustar := range map[string]func(*mirrorEnv){
		onboarding.PauseTooBig: func(m *mirrorEnv) { m.svc.MaxRepoBytes = 1 << 20 },
		onboarding.PauseSpace:  func(m *mirrorEnv) { m.svc.Space = espacioFijo{free: 1 << 20} },
	} {
		t.Run(reason, func(t *testing.T) {
			m := newMirrorEnv(t)
			gs := serveGit(t, m.linearRepo(), "")
			m.importProject(gs.URL + "/demo.git")
			mir := m.enable(gs.URL+"/demo.git", "")
			ajustar(m)
			gordo := make([]byte, 3<<20) // al azar: git no lo comprime
			if _, err := rand.Read(gordo); err != nil {
				t.Fatal(err)
			}
			m.upstream("gordo.bin", string(gordo), "sube de golpe")
			if err := m.run(mir.ID, true); err != nil {
				t.Fatal(err)
			}
			if got := m.mirror(mir.ID); got.Status != onboarding.MirrorPaused || got.PauseReason != reason || got.CloneBytes != 0 {
				t.Fatalf("el espejo debía pausarse por %s sin ocupar nada: %s %s %d", reason, got.Status, got.PauseReason, got.CloneBytes)
			}
			if _, err := os.Stat(filepath.Join(m.svc.WorkDir, "espejos", mir.ID.String()+".git")); !os.IsNotExist(err) {
				t.Fatalf("el clon que se pasó sigue en el disco: %v", err)
			}
		})
	}
}

// Mientras otra historia muy larga tiene el turno, el espejo espera: sin corrida fallida ni pausa, aun en el último intento.
func TestEspejoConOtraHistoriaLargaEspera(t *testing.T) {
	m := mirrorOver(buildEnv(t)) // sin t.Parallel: el turno de las historias largas es de todo el proceso
	gs := serveGit(t, m.linearRepo(), "")
	m.importProject(gs.URL + "/demo.git")
	mir := m.enable(gs.URL+"/demo.git", "")
	m.upstream("a.txt", "a\n", "agrega a")
	before := len(m.records())
	free := onboarding.OccupyLongHistory(t)
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	got := m.mirror(mir.ID)
	if got.Status != onboarding.MirrorActive || got.Error != "" || got.RunningSince.Valid || len(m.records()) != before {
		t.Fatalf("con el turno tomado: %+v", got)
	}
	if runs, err := m.svc.MirrorRuns(m.ctx, mir.ID, 10); err != nil || len(runs) != 0 {
		t.Fatalf("no es una corrida: %v %v", runs, err)
	}
	free()
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	if len(m.records()) != before+1 {
		t.Fatalf("suelto el turno, no entró: %+v", m.mirror(mir.ID))
	}
}
