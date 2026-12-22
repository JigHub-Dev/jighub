package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// El aviso de una propuesta guardado con el enlace viejo («/propuestas/N», sin organización) lleva a la propuesta de verdad, y
// la vista previa dice de qué trata y qué archivos toca.
func TestInboxProposalNoticeLinksAndPreviews(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	ctx := context.Background()
	u, _ := e.q.GetUserByHandle(ctx, "ana")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	row, err := e.q.InsertProposal(ctx, store.InsertProposalParams{ProjectID: p.ID, Number: 7, Title: "Una guía nueva", Trunk: "principal", BaseTx: 1, AuthorKind: "user", AuthorName: "beto", AuthorDisplay: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.InsertProposalRevision(ctx, store.InsertProposalRevisionParams{ProposalID: row.ID, Rev: 1, BaseTx: 1, ByName: "beto", Files: 1, Added: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.InsertNotification(ctx, store.InsertNotificationParams{UserID: u.ID, ProjectID: &p.ID, Kind: "propuesta", Urgency: "inmediata", Subject: "propuesta #7",
		Title: "@beto propone: Una guía nueva", Body: "1 archivo, +3 −0", Href: "/propuestas/7", Detail: []byte(`{"number":7}`)}); err != nil {
		t.Fatal(err)
	}
	b := body(e.get(t, "/para-mirar"))
	for _, want := range []string{`href="/equipo/jig/propuestas/7"`, "Propuesta", "#7 Una guía nueva", "1 archivo, +3 −0"} {
		if !strings.Contains(b, want) {
			t.Errorf("para mirar: falta %q", want)
		}
	}
	if strings.Contains(b, `href="/propuestas/7"`) {
		t.Error("el enlace viejo sin organización no debe salir")
	}
}

// La lista de propuestas repasa las quietas al abrirse y deja cambiar el plazo a quien administra el proyecto.
func TestProposalListStaleSettings(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	row, err := e.q.InsertProposal(ctx, store.InsertProposalParams{ProjectID: p.ID, Number: 1, Title: "Vieja", Trunk: "principal", BaseTx: 1, AuthorKind: "user", AuthorName: "beto", AuthorDisplay: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.InsertProposalRevision(ctx, store.InsertProposalRevisionParams{ProposalID: row.ID, Rev: 1, BaseTx: 1, ByName: "beto", Files: 1, Added: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, "UPDATE proposals SET updated_at = now() - interval '60 days' WHERE id = $1", row.ID); err != nil {
		t.Fatal(err)
	}
	b := body(e.get(t, "/equipo/jig/propuestas"))
	for _, want := range []string{"Vieja", "Propuestas sin movimiento", `name="dias"`} {
		if !strings.Contains(b, want) {
			t.Errorf("lista de propuestas: falta %q", want)
		}
	}
	got, _ := e.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: 1})
	if !got.StaleNoticedAt.Valid {
		t.Error("al abrir la lista se avisó de la propuesta quieta")
	}
	w := e.postForm(t, "/equipo/jig/propuestas/ajustes", url.Values{"activo": {"1"}, "dias": {"45"}, "cierre": {"10"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("guardar ajustes: %d", w.Code)
	}
	if st, _ := e.q.GetProposalSettings(ctx, p.ID); st.StaleDays != 45 || st.StaleCloseDays != 10 {
		t.Errorf("ajustes guardados: %+v", st)
	}
	if w := e.postForm(t, "/equipo/jig/propuestas/ajustes", url.Values{"activo": {"1"}, "dias": {"2"}, "cierre": {"10"}}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("un plazo fuera de rango se rechaza: %d", w.Code)
	}
}
