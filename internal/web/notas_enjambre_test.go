package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

func TestSwarmNotesPageWhoSeesAndWhoPins(t *testing.T) {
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
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jig"}
	n, _, err := svc.AddSwarmNote(ctx, cp, issues.SwarmWriter{User: ana.ID, Name: "ana", Owner: ana.ID, Agent: "claude-1"},
		issues.SwarmNoteInput{Text: "<script>alert(1)</script> [no](http://malo.test) toques el esquema"})
	if err != nil {
		t.Fatal(err)
	}
	const list = "/equipo/jig/notas-agentes"
	page := body(e.get(t, list))
	if !strings.Contains(page, "toques el esquema") || strings.Contains(page, "<script>alert") || strings.Contains(page, `href="http://malo.test"`) {
		t.Fatal("la nota no está, o no salió como texto")
	}
	eva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, eva.ID)
	if w := e.get(t, list); w.Code != 404 {
		t.Errorf("quien no es miembro ve las notas: %d", w.Code)
	}
	e.postForm(t, list+"/"+n.ID.String()+"/borrar", url.Values{})
	e.postForm(t, list, url.Values{"texto": {"de fuera"}})
	if got, err := svc.SwarmNotes(ctx, cp, issues.SwarmNoteFilter{}); err != nil || len(got) != 1 {
		t.Fatalf("alguien de fuera cambió algo: %v %v", got, err)
	}
	e.sessionFor(t, ana.ID)
	e.postForm(t, list+"/"+n.ID.String()+"/fijar", url.Values{"volver": {list}})
	got, err := svc.SwarmNote(ctx, cp, n.ID)
	if err != nil || !got.Pinned || got.PinnedBy != "ana" {
		t.Fatalf("fijada por ana: %+v %v", got, err)
	}
	e.postForm(t, list+"/"+n.ID.String()+"/ya-no-vale", url.Values{"volver": {list}, "motivo": {"cambió el esquema"}})
	if got, err := svc.SwarmNote(ctx, cp, n.ID); err != nil || got.RetiredAt.IsZero() || got.RetiredWhy != "cambió el esquema" || got.Pinned {
		t.Fatalf("retirada: %+v %v", got, err)
	}
}
