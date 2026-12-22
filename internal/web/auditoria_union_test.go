package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Quien une desde la web consta en la auditoría de la organización con su dirección, enlace a la propuesta y sin su título.
func TestUnirDesdeLaWebSeVeEnLaAuditoria(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Titulo que no se copia"}, "modo": {"archivo"}, "ruta": {"docs/a.md", "", ""}, "contenido": {"a\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("proponer: %d", w.Code)
	}
	base := w.Header().Get("Location")
	if w := e.postSeen(t, base+"/unir", url.Values{"version": {"1"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("unir: %d", w.Code)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'proposal.merged' AND ip <> '' AND org_id IS NOT NULL`); n != 1 {
		t.Fatalf("líneas de auditoría de la unión: %d", n)
	}
	page := expect(t, e.get(t, "/orgs/equipo/auditoria?accion=proposal.merged"), http.StatusOK, "Unió una propuesta", `href="`+base+`"`)
	if strings.Contains(page, "Titulo que no se copia") {
		t.Error("la auditoría enseña el título")
	}
}
