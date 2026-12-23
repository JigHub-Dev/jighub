package proposals_test

import (
	"testing"

	"jighub/internal/proposals"
)

// Una propuesta que solo cambia el permiso de ejecución se guarda (también para quitarlo) solo si se pide con SetMode.
func TestProponerSoloElPermisoDeEjecucion(t *testing.T) {
	ctx, svc, p, fj, ana, _, _ := newEnv(t)
	fj.execs = map[string]bool{"app:main.go": true}
	quitar := proposals.FileInput{Path: "main.go", Content: []byte("package main\n")}
	if _, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Sin pedirlo", Files: []proposals.FileInput{quitar}}); err == nil {
		t.Fatal("sin SetMode no cambia nada")
	}
	quitar.SetMode = true
	pr, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Ya no se ejecuta", Files: []proposals.FileInput{quitar}})
	if err != nil {
		t.Fatal(err)
	}
	c := filesAt(ctx, t, svc, pr, pr.Rev)["main.go"]
	if !c.ModeOnly() || c.Executable || c.Added != 0 || c.Removed != 0 {
		t.Errorf("solo el permiso, quitado: %+v", c)
	}
}
