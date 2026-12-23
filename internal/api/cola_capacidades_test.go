package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/topesagente"
)

func TestQueueSkillsAndStoppedAgent(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	const priv = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", priv+"/issues/1/queue", ana, `{"needs":["no vale"]}`); code != 422 {
		t.Fatalf("capacidad rara: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", priv+"/issues/1/queue", ana, `{"needs":["go"]}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	// Quien no tiene acceso no lo toma por declarar que sabe.
	if code, _, _ := f.send("POST", priv+"/queue/next", beto, `{"agent":"uno","can":["go"]}`); code != 404 {
		t.Fatalf("sin acceso: %d", code)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, `{}`); code != 200 || obj["taken"] != false {
		t.Fatalf("sin capacidades: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, `{"can":["go"],"max":9}`); code != 422 {
		t.Fatalf("tope imposible: %d %v", code, obj)
	}

	// Parado por un tope (un cambio en la última hora con tope de uno): no recibe trabajo, ni con su token ni con el de su persona.
	ctx := context.Background()
	limits := &topesagente.Service{Q: f.q}
	f.a.SetAgentLimits(limits)
	if err := limits.Save(ctx, f.bot.ID, f.ana.ID, topesagente.Limits{PerHour: 1}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: f.priv.ID, Tx: 1, Kind: "land", Agent: f.bot.Handle, Motive: "m", Task: "t", Folder: "f",
		LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	limits.Forget(f.bot.ID)
	for _, c := range []struct{ tok, body string }{{bot, `{"can":["go"]}`}, {ana, `{"agent":"` + f.bot.Handle + `","can":["go"]}`}} {
		if code, obj, _ := f.send("POST", priv+"/queue/next", c.tok, c.body); code != 403 || errCode(obj) != "agent_stopped" {
			t.Fatalf("parado: %d %v", code, obj)
		}
	}
	if err := limits.Resume(ctx, f.bot.ID); err != nil {
		t.Fatal(err)
	}
	code, obj, _ := f.send("POST", priv+"/queue/next", bot, `{"can":["go"]}`)
	if code != 200 || obj["taken"] != true || obj["holding"] != float64(1) || obj["limit"] != float64(3) {
		t.Fatalf("tomar: %d %v", code, obj)
	}
}
