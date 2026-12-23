package api_test

import (
	"net/url"
	"strings"
	"testing"

	"jighub/internal/authz"
)

func historiaJig(op string, _ map[string]any) (any, string) {
	switch op {
	case "verify_status":
		return map[string]any{"enabled": true, "mode": "manual", "tip": 12,
			"incident":     map[string]any{"id": 3, "reason": "tests", "opened_ms": 1797865682778, "green": 10, "suspects": []int{11, 12}, "tests": []string{"pkg::TestLogin"}},
			"reverts":      []any{map[string]any{"tx": 8, "revert_tx": 9, "agent": "bot", "motive": "rompió el login", "tests": []string{"pkg::TestLogin"}, "time_ms": 1797865000000}},
			"test_history": []any{map[string]any{"test": "pkg::TestLogin", "fails": 3, "flaky_passes": 1, "consecutive": 2, "last_ms": 1797865682000, "unstable": true}},
		}, ""
	case "runs":
		return map[string]any{"tip": 12, "kept": 2, "runs": []any{
			map[string]any{"run_id": 2, "tip": 12, "ok": false, "finished_ms": 1797865682000, "covers": map[string]any{"from": 11, "to": 12}},
			map[string]any{"run_id": 1, "tip": 10, "ok": true, "finished_ms": 1797865000000, "covers": map[string]any{"from": 1, "to": 10}},
		}}, ""
	case "tests":
		return map[string]any{"tx": 12, "tip": 12, "position": "after_green", "failed_in": map[string]any{"run_id": 2, "tip": 12},
			"failures": []any{map[string]any{"test": "TestLogin", "package": "pkg", "file": "pkg/login_test.go", "line": 7}}}, ""
	case "notices":
		return map[string]any{"now_ms": 1797865690000, "next": nil, "notices": []any{
			map[string]any{"id": "B4", "kind": "broken", "tx": 8, "tests": []string{"pkg::TestLogin"}, "claimed_by": map[string]any{"agent": "reparador-1"}},
		}}, ""
	}
	return nil, "InvalidArgument"
}

// La historia de una prueba junta lo que jig guarda; la reparación en marcha es de los miembros y quien no lee el proyecto no
// ve nada.
func TestHistoriaDeUnaPrueba(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, historiaJig)
	f.botEnCerrado(t, "contributor")
	query := "/verification/test-history?test=" + url.QueryEscape("pkg::TestLogin")

	code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado"+query, f.token(t, f.ana, f.ana, authz.ProjectRead))
	if code != 200 || obj["status"] != "failing" || obj["since_tx"] != float64(11) || obj["untrusted_text"] == "" || len(obj["limits"].([]any)) == 0 {
		t.Fatalf("de un miembro: %d %v", code, obj)
	}
	if runs := obj["red_runs"].(map[string]any); runs["red"] != float64(1) || runs["named"] != float64(1) || runs["last_green"] != float64(10) {
		t.Errorf("corridas: %v", runs)
	}
	if len(obj["reverts"].([]any)) != 1 || len(obj["incidents"].([]any)) != 1 || len(obj["repairs"].([]any)) != 1 || obj["claim"] != nil {
		t.Errorf("lo que la nombra: %v", obj)
	}

	code, obj, _, _ = f.get("/api/v1/projects/acme/abierto"+query, "")
	if code != 200 || obj["status"] != "failing" || len(obj["repairs"].([]any)) != 0 {
		t.Errorf("anónimo en público: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get("/api/v1/projects/acme/abierto/verification/test-history", ""); code != 400 {
		t.Errorf("sin test: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado"+query, ""); code != 404 {
		t.Errorf("anónimo en privado: %d %v", code, obj)
	}

	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead))
	if code, out := jh("incidente", "tomar", "acme/cerrado", "3"); code != 0 {
		t.Fatalf("tomar: %d %s", code, out)
	}
	code, out := jh("verificacion", "prueba", "acme/cerrado", "pkg::TestLogin")
	if code != 0 {
		t.Fatalf("jh: %d %s", code, out)
	}
	for _, want := range []string{"Falla ahora.", "desde @11", "@9 deshizo @8", "La tiene @claude-ana", "tomado por @reparador-1", "Incidente #3, abierto.", "jig"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	ajeno := jhDe(t, base, f.otroAgente(t))
	if code, out := ajeno("verificacion", "prueba", "acme/cerrado", "pkg::TestLogin"); code != 5 || strings.Contains(out, "deshizo") {
		t.Errorf("con un agente de otro dueño: %d %s", code, out)
	}
}
