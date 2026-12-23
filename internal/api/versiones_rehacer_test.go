package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
)

// Un agente lleva una versión de borrador a publicada y rehace sus archivos; sin project.land o siendo de otro, no.
func TestAgenteEscribeVersionesYRehaceSusArchivos(t *testing.T) {
	f := setup(t)
	f.withReleases(t)
	f.maintains(t, f.bot, f.priv)
	const base = "/api/v1/projects/acme/cerrado"
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand)
	reader := f.token(t, f.bot, f.ana, authz.ProjectRead)

	if code, o, _ := f.send("POST", base+"/releases", bot, `{"tag":"v0.1","tx":4,"notes":"n"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/releases/v0.1/rebuild", bot, ""); code != 422 {
		t.Fatalf("rehacer un borrador: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", base+"/releases/v0.1", bot, `{"title":"Otra"}`); code != 200 || o["title"] != "Otra" {
		t.Fatalf("editar: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/releases/v0.1/publish", bot, ""); code != 200 || o["state"] != "published" {
		t.Fatalf("publicar: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/releases/v0.1/rebuild", reader, ""); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("rehacer sin project.land: %d %v", code, o)
	}
	foreign := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand)
	if code, o, _ := f.send("POST", base+"/releases/v0.1/rebuild", foreign, ""); code != 404 {
		t.Fatalf("rehacer desde otra cuenta: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/releases/v0.1/rebuild", bot, ""); code != 200 {
		t.Fatalf("rehacer: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", base+"/releases/v0.1", bot, ""); code != 409 {
		t.Fatalf("borrar una publicada: %d %v", code, o)
	}
	var anotados int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM audit_events WHERE action LIKE 'release.%' AND actor_id = $1 AND token_id IS NOT NULL", f.bot.ID).Scan(&anotados); err != nil {
		t.Fatal(err)
	}
	if anotados != 4 {
		t.Fatalf("en la auditoría con el agente: %d de 4 (crear, editar, publicar, rehacer)", anotados)
	}
}
