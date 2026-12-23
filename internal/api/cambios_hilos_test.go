package api_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// Resolver un hilo de un cambio @N: con project.comment y en su cambio; un agente, solo el que abrió él, aunque responda por él
// quien mantiene.
func TestResolverUnHiloDeUnCambio(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{Conv: conv.New(f.pool, f.q)})
	base := "/api/v1/projects/acme/abierto/changes/1/comments"
	for tx := int64(1); tx <= 2; tx++ {
		if err := f.q.UpsertTrunkRecord(t.Context(), store.UpsertTrunkRecordParams{ProjectID: f.pub.ID, Tx: tx, Kind: "land", Agent: "beto", Motive: "cambio", Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}

	owner := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead)
	writer := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	thread := func(tok string) string {
		code, o, _ := f.send("POST", base, tok, `{"body":"mira esto"}`)
		if code != 201 {
			t.Fatalf("abrir hilo: %d %v", code, o)
		}
		return o["id"].(string)
	}
	ofPerson, ofBot := thread(writer), thread(bot)
	one := func(id string) string { return base + "/" + id + "/resolved" }

	if code, o, _ := f.send("PUT", one(ofPerson), reader, ""); code != 403 {
		t.Fatalf("sin project.comment: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", one(ofPerson), bot, ""); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("un agente cierra el hilo de otro: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", "/api/v1/projects/acme/abierto/changes/2/comments/"+ofBot+"/resolved", bot, ""); code != 404 {
		t.Fatalf("en otro cambio: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", one(ofBot), bot, ""); code != 204 {
		t.Fatalf("el agente cierra el suyo: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", one(ofPerson), owner, ""); code != 204 {
		t.Fatalf("una persona resuelve: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", one(ofPerson), bot, ""); code != 403 {
		t.Fatalf("un agente reabre el de otro: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", one(ofBot), bot, ""); code != 204 {
		t.Fatalf("reabre el suyo: %d %v", code, o)
	}
}
