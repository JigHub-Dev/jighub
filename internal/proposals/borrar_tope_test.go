package proposals_test

import (
	"testing"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Pasado del tope, unir una propuesta que solo borra entra: borrar nunca se frena.
func TestUnirSoloBorradosPasadoDelTope(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	ownedBy(t, pool, p.OrgID, ana.ID)
	jig := &ocupado{}
	svc.Space = spaceFor(pool, jig, 1, 0)
	pr, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Quita util", Files: []proposals.FileInput{{Path: "lib/util.go", Delete: true}}})
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	jig.bytes = 5 << 20
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number)); err != nil {
		t.Fatalf("unir lo que solo borra: %v", err)
	}
}
