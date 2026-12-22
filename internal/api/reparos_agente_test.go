package api_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/review"
	"jighub/internal/store"
)

// La ruta que usan la API, el MCP (answer_review) y jh: con project.land, un agente solo cierra el reparo que puso él.
func TestUnAgenteSoloCierraSusReparosPorAPI(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	f.a.SetTools(api.Tools{Conv: cs, Reviews: review.New(f.q, cs)})
	for _, u := range []store.User{f.ana, f.bot} {
		if err := f.q.SetProjectUserRole(t.Context(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.q.UpsertTrunkRecord(t.Context(), store.UpsertTrunkRecordParams{ProjectID: f.pub.ID, Tx: 1, Kind: "land", Agent: "beto", Motive: "cambio", Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectLand}
	ana, bot := f.token(t, f.ana, f.ana, perms...), f.token(t, f.bot, f.ana, perms...)
	base := "/api/v1/projects/acme/abierto"
	concern := func(who string) string {
		code, o, _ := f.send("POST", base+"/changes/1/reviews", who, `{"state":"concern","body":"falta una prueba"}`)
		if code != 201 {
			t.Fatalf("reparo: %d %v", code, o)
		}
		return o["id"].(string)
	}
	byAna, byBot := concern(ana), concern(bot)
	if code, o, _ := f.send("POST", base+"/reviews/"+byAna+"/resolve", bot, `{"resolution":"corregido en @2"}`); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("el agente cierra el de su responsable: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/changes/1/comments", bot, `{"body":"corregido en @2"}`); code != 201 {
		t.Fatalf("contestar: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/reviews/"+byBot+"/resolve", bot, `{}`); code != 204 {
		t.Fatalf("el suyo: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/reviews/"+byAna+"/resolve", ana, `{}`); code != 204 {
		t.Fatalf("una persona: %d %v", code, o)
	}
}
