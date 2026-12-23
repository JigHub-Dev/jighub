package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

func TestCrearProyectoDaLaOrdenDeSubida(t *testing.T) {
	const orden = "jig --server https://jig.example.com git upload . --project tienda"
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"project":{"org":"acme","slug":"tienda","visibility":"private"},"upload_command":"`+orden+`","upload_note":"Dentro de tu carpeta."}`)
	})
	ctx := context.Background()
	s := &session{d: Deps{API: fake, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
	out, err := s.createProject(ctx, createProjectInput{Org: "acme", Name: "tienda"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, orden) {
		t.Errorf("sin la orden exacta: %s", out)
	}
	// Y cómo llega lo demás de un proyecto que viene de otra forja.
	for _, want := range []string{"jh subir . --dueno acme --nombre tienda", "import_issues", "migrate_project"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q: %s", want, out)
		}
	}
	if _, err := s.createProject(ctx, createProjectInput{Org: "acme/otra", Name: "x"}); err == nil {
		t.Error("org con barra")
	}
}
