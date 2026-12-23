package api_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// Una cita desde un proyecto público llega al webhook del citado; desde uno privado no sale nada.
func TestElWebhookSoloCuentaLasCitasQueCualquieraPuedeLeer(t *testing.T) {
	f := setup(t)
	f.seedTrunk(t, f.pub, 2)
	f.seedTrunk(t, f.priv, 2)
	q := store.New(db.Joined{Pool: f.pool})
	cs := conv.New(f.pool, q)
	wh := webhooks.New(q, webhooks.Config{MasterKey: []byte("0123456789abcdef0123456789abcdef"), BaseURL: "https://hub.example.com", AllowPrivate: true})
	wh.Inline = true
	cs.SetHook(webhooks.Bridge{S: wh, Conv: cs}.Hook)
	r := hooked(t, f, wh)
	// El webhook del citado: quien lo administra puede no leer a quien lo cita.
	cited := listen(t, wh, webhooks.Scope{OrgID: f.org.ID, ProjectID: &f.pub.ID})
	ctx := conv.WithReadable(context.Background(), func(context.Context, uuid.UUID) bool { return true })
	write := func(p store.Project, body string) {
		t.Helper()
		sub := conv.Subject{Project: conv.Project{ID: p.ID, OrgID: p.OrgID, Slug: p.Slug, OrgSlug: f.org.Slug}, Kind: "land", Key: "1"}
		if _, err := cs.AddComment(ctx, sub, conv.User(f.ana.ID, f.ana.Handle), conv.CommentInput{Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	write(f.priv, "arregla abierto@2")
	if got := r.of(webhooks.ProjectCited); len(got) != 0 {
		t.Fatalf("una cita privada salió: %v", r.raw)
	}
	if len(cited.raw) != 0 {
		t.Fatalf("el citado se enteró: %v", cited.raw)
	}
	// El de la organización sí recibe lo del propio proyecto privado; ningún aviso de otro proyecto lo nombra.
	for i, body := range r.raw {
		if strings.Contains(body, "cerrado") && (r.got[i].Project == nil || r.got[i].Project.Slug != "cerrado") {
			t.Fatalf("delata el proyecto privado: %s", body)
		}
	}
	write(f.pub, "sigue en cerrado@2")
	got := r.of(webhooks.ProjectCited)
	if len(got) != 1 || got[0].Project.Slug != "cerrado" || got[0].Data["source_project"] != "acme/abierto" || got[0].Actor != f.ana.Handle {
		t.Fatalf("%v", r.raw)
	}
}
