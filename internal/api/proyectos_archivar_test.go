package api_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/authz"
)

func TestArchivarPorTokenPideElPermisoYQuePuedaHoy(t *testing.T) {
	e := setupEmpty(t)
	const private, public = "/api/v1/projects/acme/cerrado/archive", "/api/v1/projects/acme/abierto/archive"
	perms := []authz.Action{authz.ProjectRead, authz.ProjectArchive}
	ana := jhSession(e.ana, perms...)
	e.projectRole(t, e.priv, e.bot, "contributor")
	archived := func(slug string) int {
		t.Helper()
		return e.count(t, "SELECT count(*) FROM projects WHERE slug = $1 AND archived_at IS NOT NULL", slug)
	}

	if code, body := sendAs(e.h, ana, "PUT", private, ""); code != 403 {
		t.Fatalf("quien solo mantiene: %d %s", code, body)
	}
	e.projectRole(t, e.priv, e.ana, "owner")
	if code, body := sendAs(e.h, jhSession(e.ana, authz.ProjectRead, authz.ProjectSettings), "PUT", private, ""); code != 403 {
		t.Fatalf("dueña sin el permiso: %d %s", code, body)
	}
	bot := e.token(t, e.bot, e.ana, authz.ProjectRead, authz.ProjectSettings)
	req := httptest.NewRequest("PUT", private, strings.NewReader(""))
	req.Header.Set("Authorization", "Bearer "+bot)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatalf("agente sin el permiso: %d %s", w.Code, w.Body)
	}
	if code, body := sendAs(e.h, ana, "PUT", public, ""); code != 403 {
		t.Fatalf("proyecto de otro dueño: %d %s", code, body)
	}
	if archived("cerrado")+archived("abierto") != 0 {
		t.Fatal("algo quedó archivado")
	}

	if code, body := sendAs(e.h, ana, "PUT", private, ""); code != 200 || archived("cerrado") != 1 {
		t.Fatalf("archivar: %d %s", code, body)
	}
	// Archivado no se escribe, pero se reabre.
	if code, body := sendAs(e.h, ana, "DELETE", private, ""); code != 200 || archived("cerrado") != 0 {
		t.Fatalf("reabrir: %d %s", code, body)
	}
	if n := e.count(t, "SELECT count(*) FROM audit_events WHERE resource_id = 'cerrado' AND actor_id = $1 AND result <> 'denied'", e.ana.ID); n != 2 {
		t.Fatalf("auditoría: %d", n)
	}

	// El agente con el permiso marcado, y ana dueña, archiva y reabre; si ella deja de poder, él tampoco.
	con := e.token(t, e.bot, e.ana, authz.ProjectRead, authz.ProjectArchive)
	send := func(method string) (int, string) {
		req := httptest.NewRequest(method, private, strings.NewReader(""))
		req.Header.Set("Authorization", "Bearer "+con)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	if code, body := send("PUT"); code != 200 || archived("cerrado") != 1 {
		t.Fatalf("agente archiva: %d %s", code, body)
	}
	if code, body := send("DELETE"); code != 200 || archived("cerrado") != 0 {
		t.Fatalf("agente reabre: %d %s", code, body)
	}
	if n := e.count(t, "SELECT count(*) FROM audit_events WHERE resource_id = 'cerrado' AND actor_id = $1 AND on_behalf_of = $2 AND result <> 'denied'",
		e.bot.ID, e.ana.ID); n != 2 {
		t.Fatalf("auditoría del agente: %d", n)
	}
	e.projectRole(t, e.priv, e.ana, "maintainer")
	if code, body := send("PUT"); code != 403 || archived("cerrado") != 0 {
		t.Fatalf("quien responde solo mantiene: %d %s", code, body)
	}
}
