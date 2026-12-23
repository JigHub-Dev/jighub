package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/review"
	"jighub/internal/store"
)

// Un agente borra el comentario que escribió; sin project.comment, el de otro o siendo el agente de otra persona, no.
func TestAgenteBorraSoloSuComentario(t *testing.T) {
	f := setup(t)
	f.withIssues()
	cs := conv.New(f.pool, f.q)
	f.a.SetTools(api.Tools{Conv: cs, Reviews: review.New(f.q, cs)})
	ctx := context.Background()
	otro, err := f.acc.CreateAgent(ctx, f.caller(f.beto), accounts.AgentInput{Handle: "codex-beto"})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []store.User{f.ana, f.bot, otro} {
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: f.pub.ID, Tx: 1, Kind: "land", Agent: "beto", Motive: "cambio", Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectLand}
	bot, reader := f.token(t, f.bot, f.ana, perms...), f.token(t, f.bot, f.ana, authz.ProjectRead)
	ana, foreign := f.token(t, f.ana, f.ana, perms...), f.token(t, otro, f.beto, perms...)
	base := "/api/v1/projects/acme/abierto"

	if code, o, _ := f.send("POST", base+"/issues", bot, `{"title":"Uno","body":"descripción"}`); code != 201 {
		t.Fatalf("abrir: %d %v", code, o)
	}
	for _, path := range []string{base + "/issues/1/comments", base + "/changes/1/comments"} {
		code, o, _ := f.send("POST", path, bot, `{"body":"me equivoqué"}`)
		if code != 201 {
			t.Fatalf("%s: comentar: %d %v", path, code, o)
		}
		one := path + "/" + o["id"].(string)
		if code, o, _ := f.send("DELETE", one, "", ""); code != 401 {
			t.Fatalf("%s: sin token: %d %v", path, code, o)
		}
		if code, o, _ := f.send("DELETE", one, reader, ""); code != 403 {
			t.Fatalf("%s: sin project.comment: %d %v", path, code, o)
		}
		if code, o, _ := f.send("DELETE", one, foreign, ""); code != 403 || errCode(o) != "forbidden" {
			t.Fatalf("%s: agente de otra persona: %d %v", path, code, o)
		}
		if code, o, _ := f.send("DELETE", one, ana, ""); code != 403 || errCode(o) != "forbidden" {
			t.Fatalf("%s: ni quien responde por él borra por aquí: %d %v", path, code, o)
		}
		if code, o, _ := f.send("DELETE", one, bot, ""); code != 204 {
			t.Fatalf("%s: borrar lo propio: %d %v", path, code, o)
		}
		if code, o, _ := f.send("DELETE", one, bot, ""); code != 404 {
			t.Fatalf("%s: ya borrado: %d %v", path, code, o)
		}
	}
	var anotados int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE action = 'comment.delete' AND actor_id = $1 AND token_id IS NOT NULL", f.bot.ID).Scan(&anotados); err != nil {
		t.Fatal(err)
	}
	if anotados != 2 {
		t.Fatalf("en la auditoría con el agente: %d de 2", anotados)
	}
}
