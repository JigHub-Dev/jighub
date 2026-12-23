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

// Pedir revisión de un @N: con project.land; un agente no retira la solicitud que hizo otro.
func TestPedirRevisionDeUnCambio(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	f.a.SetTools(api.Tools{Conv: cs, Reviews: review.New(f.q, cs)})
	for _, u := range []store.User{f.ana, f.bot} {
		if err := f.q.SetProjectUserRole(t.Context(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.q.UpsertTrunkRecord(t.Context(), store.UpsertTrunkRecordParams{ProjectID: f.pub.ID, Tx: 1, Kind: "land", Agent: "carla", Motive: "cambio", Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectLand}
	ana, bot := f.token(t, f.ana, f.ana, perms...), f.token(t, f.bot, f.ana, perms...)
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead)
	path := "/api/v1/projects/acme/abierto/changes/1/review-requests"

	if code, o, _ := f.send("POST", path, reader, `{"reviewer":"beto"}`); code != 403 {
		t.Fatalf("sin project.land: %d %v", code, o)
	}
	code, o, _ := f.send("POST", path, ana, `{"reviewer":"beto","note":"mira la zona"}`)
	if code != 201 {
		t.Fatalf("pedir: %d %v", code, o)
	}
	list, _ := o["review_requests"].([]any)
	if len(list) != 1 {
		t.Fatalf("lista: %v", o)
	}
	id, _ := list[0].(map[string]any)["id"].(string)
	one := "/api/v1/projects/acme/abierto/review-requests/" + id
	if code, o, _ := f.send("DELETE", one, reader, ""); code != 403 {
		t.Fatalf("retirar sin project.land: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", one, bot, ""); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("un agente retira la de otro: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", one, ana, ""); code != 204 {
		t.Fatalf("quien la pidió: %d %v", code, o)
	}
	code, o, _ = f.send("POST", path, bot, `{"reviewer":"beto"}`)
	if code != 201 {
		t.Fatalf("un agente pide: %d %v", code, o)
	}
	list, _ = o["review_requests"].([]any)
	id, _ = list[0].(map[string]any)["id"].(string)
	if code, o, _ := f.send("DELETE", "/api/v1/projects/acme/abierto/review-requests/"+id, bot, ""); code != 204 {
		t.Fatalf("el agente retira la suya: %d %v", code, o)
	}
}
