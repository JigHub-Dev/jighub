package web_test

import (
	"context"
	"net/http"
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

func TestModeracionEnBloqueDeUnaCuenta(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Compra ya"}, "texto": {"publicidad"}})
	m.other.cpost(t, "/equipo/jig/discusiones/1/comentarios", url.Values{"body": {"más publicidad"}})
	hidden := func() (comments, discussions int) {
		_ = m.pool(t).QueryRow(ctx, `SELECT count(*) FROM conv_moderation WHERE kind='hidden'`).Scan(&comments)
		_ = m.pool(t).QueryRow(ctx, `SELECT count(*) FROM discussions WHERE hidden`).Scan(&discussions)
		return
	}
	form := url.Values{"cuenta": {"@beto"}, "accion": {"ocultar"}, "desde": {"24h"}, "motivo": {"spam"}}
	// Ni un agente ni quien no mantiene.
	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent} {
		if w := who.cpost(t, "/equipo/jig/moderacion/en-bloque", form); w.Code == http.StatusSeeOther {
			t.Errorf("%s no modera en bloque: %d", name, w.Code)
		}
	}
	// A quien tiene un rol no se le aplica.
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/en-bloque", url.Values{"cuenta": {"robot"}, "accion": {"ocultar"}, "desde": {"todo"}, "motivo": {"spam"}}), 303)
	if c, d := hidden(); c != 0 || d != 0 {
		t.Fatalf("nada debía ocultarse: %d %d", c, d)
	}
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/en-bloque", form), 303)
	if c, d := hidden(); c < 1 || d != 1 {
		t.Fatalf("se oculta su comentario y su discusión: %d %d", c, d)
	}
	form.Set("accion", "restaurar")
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/en-bloque", form), 303)
	if c, d := hidden(); c != 0 || d != 0 {
		t.Errorf("restaurar devuelve todo: %d %d", c, d)
	}
	var n int
	if err := m.pool(t).QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action IN ('moderation.account.hide','moderation.account.show')`).Scan(&n); err != nil || n != 2 {
		t.Errorf("auditoría: %d %v", n, err)
	}
}
