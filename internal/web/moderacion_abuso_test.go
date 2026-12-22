package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"
)

// Un reporte contra quien mantiene el proyecto no le llega a ella, y sin cuenta se puede reportar sin repetir filas.
func TestReporteContraQuienModeraVaALaInstalacion(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	expect(t, m.owner.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"De quien mantiene"}, "texto": {"texto"}}), 303)
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones/1/reportar", url.Values{"motivo": {"suplantacion"}, "detalle": {"detalle-privado"}}), 303)

	var escalated bool
	if err := m.pool(t).QueryRow(ctx, `SELECT escalated FROM reports`).Scan(&escalated); err != nil {
		t.Fatal(err)
	}
	if !escalated {
		t.Fatal("el reporte contra quien mantiene debe ir a la instalación")
	}
	if b := body(m.owner.get(t, "/equipo/jig/moderacion")); strings.Contains(b, "detalle-privado") {
		t.Error("la cola del proyecto enseña el reporte a la denunciada")
	}

	nadie := m.anonimo()
	for range 2 {
		expect(t, nadie.cpost(t, "/reportar", url.Values{"direccion": {"/equipo/jig/issues/1"}, "motivo": {"phishing"}}), 303)
	}
	var n int
	if err := m.pool(t).QueryRow(ctx, `SELECT count(*) FROM reports WHERE reporter_id IS NULL AND target_kind = 'url'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("reportes sin cuenta: %d, se esperaba 1", n)
	}
}
