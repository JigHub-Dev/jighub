package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

func TestRecadosEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	_, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	ana, _ := e.q.GetUserByHandle(ctx, "ana")
	svc := issues.New(e.pool(t), e.q, conv.New(e.pool(t), e.q), labels.New(e.q, conv.New(e.pool(t), e.q)))
	pending := func() []issues.Errand {
		got, err := svc.PendingErrands(ctx, issues.ErrandReader{Accounts: []uuid.UUID{ana.ID}, Agent: "claude-1"}, true)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	const page = "/equipo/jig/enjambre/recados"
	e.postForm(t, page, url.Values{"volver": {page}, "agente": {"claude-1"}, "texto": {"<script>alert(1)</script> deja eso"}})
	sent := pending()
	if len(sent) != 1 || sent[0].Relation != issues.ErrandResponsible || sent[0].ViaToken {
		t.Fatalf("mandado desde la web: %+v", sent)
	}
	if out := body(e.get(t, page)); !strings.Contains(out, "deja eso") || !strings.Contains(out, "Aún no le llegó") || strings.Contains(out, "<script>alert") {
		t.Error("la página no enseña el recado sin acuse, como texto")
	}
	retract := page + "/" + sent[0].ID.String() + "/retirar"

	// Miembro sin relación con ese agente: ni lo ve ni lo retira.
	leo, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "leo", DisplayName: "Leo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: leo.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	e.lectorDeJig(t, leo.ID) // el proyecto es privado: sin rol en él se responde 404
	e.sessionFor(t, leo.ID)
	if w := e.get(t, page); w.Code != 200 || strings.Contains(body(w), "deja eso") {
		t.Errorf("otro miembro ve un recado ajeno: %d", w.Code)
	}
	e.postForm(t, retract, url.Values{"volver": {page}})

	eva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, eva.ID)
	if w := e.get(t, page); w.Code != 404 {
		t.Errorf("quien no es miembro ve la página: %d", w.Code)
	}
	e.postForm(t, page, url.Values{"agente": {"claude-1"}, "texto": {"de fuera"}})
	e.postForm(t, retract, url.Values{})
	if got := pending(); len(got) != 1 {
		t.Fatalf("alguien sin derecho cambió algo: %+v", got)
	}

	e.sessionFor(t, ana.ID)
	e.postForm(t, retract, url.Values{"volver": {page}})
	if got := pending(); len(got) != 0 {
		t.Fatalf("retirado: %+v", got)
	}
}

// Desde «me toca revisar», donde sale el agente atascado, se le contesta con un recado en un paso.
func TestRecadoDesdeMeTocaRevisar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	ana, _ := e.q.GetUserByHandle(ctx, "ana")
	svc := issues.New(e.pool(t), e.q, conv.New(e.pool(t), e.q), labels.New(e.q, conv.New(e.pool(t), e.q)))
	cp := conv.Project{ID: p.ID, OrgID: org.ID, Slug: p.Slug, OrgSlug: org.Slug}
	if _, err := svc.SayProgress(ctx, cp, issues.Taker{Actor: conv.Actor{UserID: &ana.ID}, Agent: "claude-1"}, "", true); err != nil {
		t.Fatal(err)
	}
	const page = "/por-revisar?de=todo"
	if out := body(e.get(t, page)); !strings.Contains(out, `action="/equipo/jig/enjambre/recados"`) {
		t.Fatal("la fila del atascado no ofrece el recado")
	}
	w := e.postForm(t, "/equipo/jig/enjambre/recados", url.Values{"volver": {page}, "agente": {"claude-1"}, "texto": {"usa la otra"}})
	if got := w.Header().Get("Location"); got != page {
		t.Errorf("volvió a %q", got)
	}
	got, err := svc.PendingErrands(ctx, issues.ErrandReader{Accounts: []uuid.UUID{ana.ID}, Agent: "claude-1"}, true)
	if err != nil || len(got) != 1 {
		t.Fatalf("recado: %v %+v", err, got)
	}
}
