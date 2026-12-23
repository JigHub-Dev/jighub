package proposals_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Con el candado de los topes en manos de otro, crear no se queda para siempre con la memoria apartada.
func TestCrearNoEsperaUnCandadoSinPlazo(t *testing.T) {
	ctx, svc, p, _, ana, _, pool := newEnv(t)
	defer proposals.SetLockedTimeout(500 * time.Millisecond)()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err := store.New(tx).LockProposalLimit(ctx, ana.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := svc.Create(ctx, p, ana, readme("uno"))
		done <- err
	}()
	select {
	case err := <-done:
		var busy *tope.MemoryError
		if !errors.As(err, &busy) {
			t.Fatalf("quiero «ocupado», sale %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("se quedó esperando el candado")
	}
}

// Con la propuesta en manos de otro (una unión larga), la subida en segundo plano no la espera con la memoria apartada, y sube
// cuando se suelta.
func TestSubidaNoEsperaElCerrojoConMemoria(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("Guía", proposals.FileInput{Path: "docs/guia.md", Content: []byte("uno\n")})
	unlock := e.svc.LockProposal(pr.ID)
	e.svc.SetTrunkSyncInline(false)
	before := tope.Heavy.Used()
	if _, err := e.svc.AddRevision(e.ctx, e.p, e.ana, pr.Number, proposals.Input{Files: []proposals.FileInput{{Path: "docs/guia.md", Content: []byte("dos\n")}}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second) // la subida ya apartó memoria y topó con el cerrojo
	// Entre intento e intento no retiene nada: en unos segundos la memoria vuelve a su sitio con el cerrojo aún tomado.
	free := false
	for end := time.Now().Add(20 * time.Second); !free && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		free = tope.Heavy.Used() <= before // lo que quedara de antes puede soltarse entretanto
	}
	if !free {
		t.Errorf("espera el cerrojo con la memoria apartada (antes %d, ahora %d)", before, tope.Heavy.Used())
	}
	unlock()
	e.svc.Wait()
	now, err := e.svc.Get(e.ctx, e.p, pr.Number)
	if err != nil {
		t.Fatal(err)
	}
	if c := e.check(now, "verde"); strings.HasPrefix(c.Detail, "Subiendo") {
		t.Fatalf("no subió al soltarse el cerrojo: %+v", c)
	}
}
