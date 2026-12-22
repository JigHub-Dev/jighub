package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Al apagarse, /listo deja de decir listo y los flujos en vivo se cierran pidiendo volver pronto; la reconexión con Last-Event-ID
// trae lo que se publicó entre medias.
func TestApagadoOrdenado(t *testing.T) {
	e := newSSEEnv(t)
	var flujos []*flujo
	for _, path := range []string{"/equipo/jig/eventos", "/para-mirar/eventos"} {
		f := e.abre(t, path, nil)
		f.hasta(t, "retry: 3000", 2*time.Second)
		flujos = append(flujos, f)
	}
	e.srv.Drain()
	for _, f := range flujos {
		f.hasta(t, "retry: 1000", 2*time.Second)
		fin := time.After(2 * time.Second)
		for abierto := true; abierto; {
			select {
			case _, abierto = <-f.lines:
			case <-fin:
				t.Fatal("el flujo sigue abierto")
			}
		}
	}
	w := e.get(t, "/listo")
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"apagando":true`) {
		t.Fatalf("/listo al apagarse: %d %s", w.Code, w.Body.String())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if !e.srv.Wait(ctx) {
		t.Fatal("sin tareas en segundo plano no hay nada que esperar")
	}
}
