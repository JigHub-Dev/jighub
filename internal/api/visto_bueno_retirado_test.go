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

// Cada cuenta retira solo su visto bueno: queda en la lista como retirado, deja de contar y el reparo no se toca.
func TestCadaUnoRetiraSoloSuVistoBueno(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	rs := review.New(f.q, cs)
	f.a.SetTools(api.Tools{Conv: cs, Reviews: rs})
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
	path := "/api/v1/projects/acme/abierto/changes/1/reviews"
	add := func(who, body string) {
		if code, o, _ := f.send("POST", path, who, body); code != 201 {
			t.Fatalf("revisar: %d %v", code, o)
		}
	}
	count := func(want review.Summary) {
		got, err := rs.Summaries(t.Context(), conv.Project{ID: f.pub.ID, OrgID: f.org.ID}, []uint64{1})
		if err != nil || got[1] != want {
			t.Fatalf("resumen: %+v %v, quería %+v", got[1], err, want)
		}
	}
	add(ana, `{"state":"ok"}`)
	add(ana, `{"state":"concern","body":"falta una prueba"}`)
	if code, o, _ := f.send("DELETE", path, bot, ""); code != 409 {
		t.Fatalf("el agente retira el de su responsable: %d %v", code, o)
	}
	add(bot, `{"state":"ok"}`)
	count(review.Summary{OK: 1, Open: 1, AgentOK: 1})
	if code, o, _ := f.send("DELETE", path, ana, ""); code != 204 {
		t.Fatalf("retirar el propio: %d %v", code, o)
	}
	count(review.Summary{Open: 1, AgentOK: 1})
	if code, o, _ := f.send("DELETE", path, ana, ""); code != 409 {
		t.Fatalf("sin visto bueno vigente (el reparo no se retira): %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", path, bot, ""); code != 204 {
		t.Fatalf("el agente retira el suyo: %d %v", code, o)
	}
	count(review.Summary{Open: 1})
}
