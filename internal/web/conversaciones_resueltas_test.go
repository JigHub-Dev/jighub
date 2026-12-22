package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestExigirConversacionesResueltas(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	propuestaConCodigo(t, e)
	base := "/equipo/jig/propuestas/1/cambio/1"
	if w := e.postForm(t, "/equipo/jig/propuestas/ajustes", url.Values{"seccion": {"unir"}, "resueltas": {"si"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("ajuste: %d", w.Code)
	}
	var n int
	if err := e.pl.QueryRow(context.Background(), "select count(*) from audit_events where action = 'project.rules.changed'").Scan(&n); err != nil || n != 1 {
		t.Errorf("el ajuste no quedó en la auditoría: %d %v", n, err)
	}
	if w := e.post(t, base+"/comentarios", nil, map[string]string{"json": `{"body":"esto falta","path":"f.go","side":"new","line":3}`}); w.Code != http.StatusCreated {
		t.Fatalf("comentario: %d", w.Code)
	}
	if b := body(e.get(t, "/equipo/jig/propuestas/1")); !strings.Contains(b, "Queda 1 conversación sin resolver") {
		t.Error("la propuesta no dice por qué no se puede unir")
	}
	if w := e.postForm(t, "/equipo/jig/propuestas/1/unir", url.Values{"version": {"1"}}); w.Code == http.StatusSeeOther {
		t.Error("se unió con una conversación abierta")
	}
}
