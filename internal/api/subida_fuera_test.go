package api_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Lo que la subida dejó fuera solo lo anota quien puede pedir la migración del proyecto: una persona que ajuste sus ajustes.
func TestLoQueNoSubioSoloLoAnotaQuienPuedeMigrar(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	send := func(project, token string) int {
		body := `{"excluded_count":2,"excluded":[{"path":"datos.bin","why":"demasiado grande"},{"path":"a\nb","why":"x"}]}`
		req := httptest.NewRequest("POST", "/api/v1/projects/acme/"+project+"/upload-excluded", strings.NewReader(body))
		req.RemoteAddr = "198.51.100.3:5555"
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		f.serve(w, req)
		return w.Code
	}
	stored := func() (n int) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM project_upload_excluded`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)
	f.projectRole(t, f.priv, f.bot, "maintainer")
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	for name, c := range map[string]struct {
		project, token string
		want           int
	}{
		"sin cuenta":                         {"abierto", "", 401},
		"quien entra cambios pero no ajusta": {"abierto", beto, 403},
		"quien no ve el proyecto":            {"cerrado", beto, 404},
		"un agente, aunque pueda ajustar":    {"cerrado", bot, 403},
	} {
		if got := send(c.project, c.token); got != c.want {
			t.Errorf("%s: %d, se esperaba %d", name, got, c.want)
		}
	}
	if n := stored(); n != 0 {
		t.Fatalf("quien no puede dejó %d filas", n)
	}
	if got := send("cerrado", f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)); got != 204 {
		t.Fatalf("quien mantiene el proyecto: %d", got)
	}
	row, err := f.q.GetUploadExcluded(ctx, f.priv.ID)
	if err != nil || row.Total != 2 || !strings.Contains(string(row.Files), "datos.bin") || strings.Contains(string(row.Files), `a\nb`) {
		t.Fatalf("guardado: %d %s %v", row.Total, row.Files, err)
	}
}
