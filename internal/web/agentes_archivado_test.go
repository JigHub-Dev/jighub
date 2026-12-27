package web_test

import (
	"net/http"
	"net/url"
	"testing"
)

// Un proyecto archivado es de solo lectura: preparar agentes en él no les da acceso.
func TestPrepararAgentesNoDaAccesoEnUnArchivado(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	p := jigDelAlta(t, e)
	e.sql(t, `UPDATE projects SET archived_at = now() WHERE id = $1`, p.ID)
	roles := func() int {
		return e.cuenta(t, `SELECT count(*) FROM project_roles_live r JOIN users u ON u.id = r.user_id WHERE u.handle = 'arch-bot'`)
	}

	expect(t, e.cpost(t, "/ajustes/agentes-lote", url.Values{"nombres": {"arch-bot"}, "proyecto": {p.ID.String()}, "rol_proyecto": {"contributor"}}),
		http.StatusOK, "es de solo lectura")
	if n := roles(); n != 0 {
		t.Fatalf("el alta de varios dio %d accesos en un archivado", n)
	}
	expect(t, e.cpost(t, "/ajustes/agentes-varios", url.Values{"accion": {"acceso"}, "agente": {"arch-bot"}, "proyecto": {p.ID.String()}, "rol": {"contributor"}}),
		http.StatusOK, "es de solo lectura")
	if n := roles(); n != 0 {
		t.Fatalf("configurar varios dio %d accesos en un archivado", n)
	}
}
