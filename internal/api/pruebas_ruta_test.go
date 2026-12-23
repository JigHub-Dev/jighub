package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

func roturasJig(op string, _ map[string]any) (any, string) {
	switch op {
	case "verify_status":
		return map[string]any{"enabled": true, "tip": 3, "reverts": []any{
			map[string]any{"tx": 2, "revert_tx": 3, "agent": "bot", "motive": "rompió", "tests": []string{"pkg::TestLogin"}, "time_ms": 1797865000000},
		}}, ""
	case "folders": // con la punta en 0 el índice de rutas se da por puesto al día
		return map[string]any{"tip": 0, "folders": []any{}}, ""
	}
	return nil, "InvalidArgument"
}

// Solo salen las pruebas de los cambios que tocaron la ruta; quien no lee el proyecto no ve nada.
func TestPruebasRotasPorRuta(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{JD: fakeJigd(t, roturasJig), SearchDB: f.pool})
	for _, x := range []struct {
		path string
		tx   int
	}{{"src/a.go", 2}, {"otro/b.go", 1}} {
		if _, err := f.pool.Exec(context.Background(), `INSERT INTO path_touch (project_id, path, tx, op) VALUES ($1, $2, $3, 'modify')`, f.priv.ID, x.path, x.tx); err != nil {
			t.Fatal(err)
		}
	}
	base := "/api/v1/projects/acme/cerrado/verification/path-failures"
	token := f.token(t, f.ana, f.ana, authz.ProjectRead)
	for _, path := range []string{"src", "src/a.go"} {
		code, obj, _, _ := f.get(base+"?path="+path, token)
		if code != 200 || obj["attributed"] != float64(1) || len(obj["tests"].([]any)) != 1 || len(obj["changes"].([]any)) != 1 {
			t.Fatalf("%s: %d %v", path, code, obj)
		}
	}
	// Una ruta que ningún cambio atribuido tocó, también un trozo de nombre, no da nada.
	for _, path := range []string{"otro", "sr"} {
		if code, obj, _, _ := f.get(base+"?path="+path, token); code != 200 || len(obj["tests"].([]any)) != 0 || len(obj["limits"].([]any)) == 0 {
			t.Errorf("%s: %d %v", path, code, obj)
		}
	}
	if code, obj, _, _ := f.get(base, token); code != 400 {
		t.Errorf("sin path: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get(base+"?path=src", ""); code != 404 {
		t.Errorf("anónimo en privado: %d %v", code, obj)
	}

	f.botEnCerrado(t, "contributor")
	url := f.servidor(t)
	jh := jhDe(t, url, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead))
	if code, out := jh("verificacion", "roturas", "acme/cerrado", "src"); code != 0 || !strings.Contains(out, "pkg::TestLogin") || !strings.Contains(out, "@2") {
		t.Errorf("jh: %d %s", code, out)
	}
	ajeno := jhDe(t, url, f.otroAgente(t))
	if code, out := ajeno("verificacion", "roturas", "acme/cerrado", "src"); code != 5 || strings.Contains(out, "TestLogin") {
		t.Errorf("con un agente de otro dueño: %d %s", code, out)
	}
}
