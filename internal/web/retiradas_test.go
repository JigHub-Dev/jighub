package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Lo oculto lo ve su autora con el motivo, apela una vez, lo decide quien modera y quien reportó sabe en qué quedó.
func TestRetiradaConMotivoApelacionYReporte(t *testing.T) {
	m := newModEnv(t)
	loc := m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Una pregunta de beto"}, "texto": {"cuerpo de la discusión"}}).Header().Get("Location")
	if !strings.Contains(loc, "/discusiones/1") {
		t.Fatalf("beto abre la discusión: %s", loc)
	}
	loc = m.other.cpost(t, "/equipo/jig/discusiones/1/comentarios", url.Values{"body": {"compra pastillas-xyz"}}).Header().Get("Location")
	if !strings.Contains(loc, "#c-") {
		t.Fatalf("beto comenta: %s", loc)
	}
	cid := loc[strings.Index(loc, "#c-")+3:]
	expect(t, m.owner.cpost(t, "/equipo/jig/comentarios/"+cid+"/ocultar", url.Values{"motivo": {"spam"}}), 303)

	if n := m.notices(t, m.beto.ID, "retirada", ""); n != 1 {
		t.Fatalf("avisos de retirada: %d", n)
	}
	expect(t, m.other.get(t, "/equipo/jig/discusiones/1"), 200, "Ver el motivo y apelar")
	expect(t, m.other.get(t, "/moderacion/retiradas"), 200, "Un comentario en equipo/jig", "Motivo: ", "Apelar")
	var id string
	if err := m.pool(t).QueryRow(context.Background(), `SELECT id::text FROM takedowns WHERE ref = $1`, cid).Scan(&id); err != nil {
		t.Fatal(err)
	}

	// Un agente no apela ni resuelve; la otra parte no llega a la apelación de nadie.
	m.agent.cpost(t, "/moderacion/retiradas/"+id+"/apelar", url.Values{"texto": {"del agente"}})
	m.other.cpost(t, "/moderacion/retiradas/"+id+"/apelar", url.Values{"texto": {"no era publicidad"}})
	m.other.cpost(t, "/moderacion/retiradas/"+id+"/apelar", url.Values{"texto": {"segunda vez"}})
	var appeal string
	if err := m.pool(t).QueryRow(context.Background(), `SELECT appeal FROM takedowns WHERE id = $1`, id).Scan(&appeal); err != nil {
		t.Fatal(err)
	}
	if appeal != "no era publicidad" {
		t.Fatalf("la apelación es de la persona y solo una: %q", appeal)
	}
	expect(t, m.owner.get(t, "/equipo/jig/moderacion"), 200, "Apelaciones de lo oculto", "no era publicidad")
	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent} {
		if w := who.cpost(t, "/moderacion/retiradas/"+id+"/resolver", url.Values{"decision": {"restaurar"}, "motivo": {"yo"}}); w.Code != http.StatusNotFound {
			t.Errorf("%s no resuelve: %d", name, w.Code)
		}
	}
	expect(t, m.owner.cpost(t, "/moderacion/retiradas/"+id+"/resolver", url.Values{"decision": {"restaurar"}, "motivo": {"me equivoqué"}, "volver": {"/equipo/jig/moderacion"}}), 303)
	if hiddenCount(t, m) != 0 {
		t.Fatal("el comentario vuelve a verse")
	}
	if m.notices(t, m.beto.ID, "retirada-resuelta", "") != 1 {
		t.Fatal("beto se entera de la decisión")
	}
	expect(t, m.other.get(t, "/moderacion/retiradas"), 200, "Restaurado tras tu apelación", "me equivoqué")

	// Un reporte cerrado avisa a quien lo puso, sin contar nada de la otra parte.
	m.sql(t, `INSERT INTO reports (reporter_id, target_kind, target_id, target_label, reason) VALUES ($1, 'user', 'x', 'etiqueta-reservada', 'spam')`, m.beto.ID)
	expect(t, m.other.get(t, "/moderacion/mis-reportes"), 200, "Sin revisar todavía")
	m.sql(t, `UPDATE reports SET state = 'descartado' WHERE reporter_id = $1`, m.beto.ID)
	if m.notices(t, m.beto.ID, "reporte-revisado", "") != 1 {
		t.Fatal("beto se entera de que se revisó")
	}
	b := body(m.other.get(t, "/moderacion/mis-reportes"))
	if !strings.Contains(b, "Revisado: no se actuó") || strings.Contains(b, "etiqueta-reservada") {
		t.Errorf("mis reportes: %s", b)
	}
}
