package proposals_test

import (
	"errors"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
)

// Si no se puede leer el destino de un renombre (jig falla, o pesa más de lo que se lee), no se escribe encima.
func TestUnirUnRenombreNoPisaUnDestinoQueNoSePudoLeer(t *testing.T) {
	for name, fault := range map[string]error{
		"jig falla":  errors.New("jig caído"),
		"muy grande": &jigd.ContentTooLarge{Path: "lib/nuevo.go", Max: proposals.MaxFileBytes},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, svc, p, fj, ana, carmen, _ := newEnv(t)
			patch := "diff --git a/lib/util.go b/lib/nuevo.go\nrename from lib/util.go\nrename to lib/nuevo.go\n"
			pr, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Renombra", Patch: patch})
			if err != nil {
				t.Fatal(err)
			}
			fj.seed("app", map[string]string{"README.md": "# app\n", "main.go": "package main\n", "lib/util.go": "package lib\n", "lib/nuevo.go": "de otro\n"})
			fj.readErrs = map[string]error{"lib/nuevo.go": fault}
			if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, pr.Rev); err == nil || len(fj.lands) != 0 {
				t.Fatalf("no debía entrar: %v, %+v", err, fj.lands)
			}
		})
	}
}
