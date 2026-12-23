package web_test

import (
	"net/url"
	"testing"
)

// Guardar los ajustes de troncos desde la web deja la misma línea de auditoría que hacerlo por la API.
func TestAjustesDeTroncosQuedanEnLaAuditoria(t *testing.T) {
	toy := &marcasToy{tip: 3}
	toy.prod.Store(1)
	e := newMarcasEnv(t, trunkJigd(t), toy)
	expect(t, e.postForm(t, "/equipo/jig/troncos/ajustes", url.Values{"por_responsable": {"2"}, "proposito": {"lo de siempre"}}), 303)
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'project.updated' AND detail->>'troncos_por_responsable' = '2'`); n != 1 {
		t.Errorf("líneas de auditoría: %d", n)
	}
}
