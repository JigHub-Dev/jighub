package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
)

// Sin poder mirar si la cuenta está limitada en el proyecto, el comentario no se guarda y se dice que se reintente.
func TestComentarEsperaASaberElBloqueo(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const path = "/equipo/jig/cambio/2/comentarios"
	e.post(t, path, url.Values{"body": {"Antes"}}, nil)
	e.sql(t, `ALTER TABLE project_blocks RENAME TO project_blocks_fuera`)
	w := e.post(t, path, url.Values{"body": {"Despues"}}, nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("sin saber si está limitada: %d", w.Code)
	}
	var antes, despues int
	if err := e.pl.QueryRow(context.Background(), `SELECT count(*) FILTER (WHERE body = 'Antes'), count(*) FILTER (WHERE body = 'Despues') FROM conv_comments`).Scan(&antes, &despues); err != nil {
		t.Fatal(err)
	}
	if antes != 1 || despues != 0 {
		t.Errorf("comentarios guardados: %d y %d", antes, despues)
	}
}
