package migrate_test

import (
	"strings"
	"testing"

	"jighub/internal/migrate"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

// En un proyecto nuevo que nace sin issues ni discusiones por los ajustes de la organización, la migración que trae contenido
// para ellas las deja encendidas y lo dice; la que no trae nada para la wiki la deja apagada.
func TestProyectoNuevoEnciendeLasSeccionesConContenido(t *testing.T) {
	e := newEnv(t)
	newFakeDiscussions(e.gh)
	e.gh.token = discToken
	if _, err := e.q.UpsertOrgNewProjectSettings(e.ctx, store.UpsertOrgNewProjectSettingsParams{OrgID: e.org.ID, Labels: []byte("[]"),
		IssuesOff: true, WikiOff: true, DiscussionsOff: true}); err != nil {
		t.Fatal(err)
	}
	req := e.fresh("nuevo", migrate.PieceIssues, migrate.PieceDiscussions)
	req.Token = discToken
	m := e.start(req)
	e.run(m.ID)
	p, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: "nuevo", Name: "nuevo", JigdProject: "equipo-nuevo", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if !p.IssuesOff || !p.WikiOff || p.DiscussionsOn {
		t.Fatalf("no nació apagado: %+v", p)
	}
	if _, err := e.q.FinishImport(e.ctx, store.FinishImportParams{ID: *m.ImportID, State: onboarding.StDone, Detail: "Lista", ProjectID: &p.ID}); err != nil {
		t.Fatal(err)
	}
	e.run(m.ID)
	if d := e.get(m.ID); d.State != migrate.StDone {
		t.Fatalf("estado %s: %s", d.State, d.Error)
	}
	if p, err = e.q.GetProjectByID(e.ctx, p.ID); err != nil || p.IssuesOff || !p.WikiOff || !p.DiscussionsOn {
		t.Fatalf("issues_off=%v wiki_off=%v discussions_on=%v %v", p.IssuesOff, p.WikiOff, p.DiscussionsOn, err)
	}
	for _, piece := range []string{migrate.PieceIssues, migrate.PieceDiscussions} {
		if detail := e.step(m.ID, piece).Detail; !strings.Contains(detail, "Se dejó encendida") {
			t.Errorf("%s no lo dice: %s", piece, detail)
		}
	}
}
