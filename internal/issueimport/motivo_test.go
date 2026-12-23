package issueimport

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReasonNeverShowsTheTechnicalDetail(t *testing.T) {
	const token = "tk-secreto-123"
	html := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<html>")) }))
	defer html.Close()
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"mal ` + token + ` en https://ana:clave@interno/x?private_token=abc"}`))
	}))
	defer echo.Close()
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()

	for base, want := range map[string]string{
		html.URL: "la respuesta de GitHub no se entiende",
		gone.URL: "no pude hablar con GitHub: la conexión falló",
		echo.URL: "GitHub respondió 500: mal *** en https://***@interno/x?***",
	} {
		g := NewGitHub(token, Repo{Owner: "acme", Name: "app"})
		g.Base = base
		err := g.Check(context.Background())
		if err == nil || err.Error() != want || Reason(err) != want {
			t.Errorf("motivo = %v, quería %q", err, want)
		}
	}

	long := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"` + strings.Repeat("x", 190) + token + `"}`))
	}))
	defer long.Close()
	g := NewGitHub(token, Repo{Owner: "acme", Name: "app"})
	g.Base = long.URL
	if err := g.Check(context.Background()); err == nil || strings.Contains(err.Error(), token[:6]) {
		t.Errorf("un trozo del token sale al recortar: %v", err)
	}

	db := errors.New(`ERROR: duplicate key value violates unique constraint "issues_pkey" (SQLSTATE 23505)`)
	if got := Reason(db); strings.Contains(got, "SQLSTATE") || !strings.Contains(got, "registro") {
		t.Errorf("un fallo interno se enseña tal cual: %q", got)
	}
	for _, err := range []error{errGitHubNotFound, errGitHubAuth, errGitHubScope, limitf("solo se trajeron los primeros %d comentarios", 3), &budgetError{"lo descargado de GitHub pasa de 1 MiB"}} {
		if Reason(err) != err.Error() {
			t.Errorf("un mensaje para la persona se perdió: %q -> %q", err, Reason(err))
		}
	}
}
