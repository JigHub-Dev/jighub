package proposals_test

import (
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// El historial de jig lo lee quien lee el proyecto, vea o no el de origen, y no se reescribe: las notas de la unión dicen que viene de
// otro proyecto, sin el rango, solo si el origen es público al unir, y las de la copia de prueba no lo dicen nunca.
func TestLasNotasDeJigSoloMencionanUnOrigenPublico(t *testing.T) {
	const mencion = "Viene de otro proyecto"
	for _, c := range []struct {
		name, atPropose, atMerge string
		says                     bool
	}{
		{"público", "public", "public", true},
		{"privado", "private", "private", false},
		{"interno", "internal", "internal", false},
		{"deja de ser público antes de unir", "public", "private", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newTrunkEnv(t)
			fork, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.p.OrgID, Slug: "app-ana", Name: "app-ana", JigdProject: "app-ana", Visibility: c.atPropose})
			if err != nil {
				t.Fatal(err)
			}
			if err := e.q.SetProjectOrigin(e.ctx, store.SetProjectOriginParams{ID: fork.ID, OriginProjectID: &e.p.ID}); err != nil {
				t.Fatal(err)
			}
			fork.OriginProjectID = &e.p.ID
			e.tj.seed("app-ana", map[string]string{"main.go": "package main\n"})
			e.tj.seed("app-ana", map[string]string{"main.go": "package main // del derivado\n"})
			e.tj.diffs["app-ana"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "main.go", Op: "modify"}}}

			if err := e.q.SetProjectUserRole(e.ctx, store.SetProjectUserRoleParams{OrgID: e.p.OrgID, ProjectID: fork.ID, UserID: &e.ana.ID, Role: "maintainer"}); err != nil {
				t.Fatal(err)
			}
			pr, err := e.svc.Create(e.ctx, e.p, e.ana, proposals.Input{Title: "Del derivado", Source: &proposals.SourceInput{Project: fork, From: 1, To: 2, Consent: true}})
			if err != nil {
				t.Fatal(err)
			}
			if len(e.tj.lands) != 1 {
				t.Fatalf("la copia de prueba: %d lands", len(e.tj.lands))
			}
			if copied := e.tj.lands[0].Motive + e.tj.lands[0].Notes; strings.Contains(copied, "otro proyecto") || strings.Contains(copied, "@1..@2") {
				t.Fatalf("la copia de prueba dice de dónde viene: %q", copied)
			}
			if _, err := e.q.SetProjectVisibility(e.ctx, store.SetProjectVisibilityParams{ID: fork.ID, Visibility: c.atMerge}); err != nil {
				t.Fatal(err)
			}
			if _, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number)); err != nil {
				t.Fatal(err)
			}
			if len(e.tj.grafts) != 1 {
				t.Fatalf("injertos: %+v", e.tj.grafts)
			}
			sent := e.tj.grafts[0].Motive + "\n" + e.tj.grafts[0].Notes
			if strings.Contains(sent, mencion) != c.says {
				t.Errorf("mención del origen en las notas (se esperaba %v): %q", c.says, sent)
			}
			if strings.Contains(sent, "@1..@2") || strings.Contains(sent, "app-ana") || !c.says && strings.Contains(sent, "otro proyecto") {
				t.Errorf("el origen se filtra: %q", sent)
			}
		})
	}
}
