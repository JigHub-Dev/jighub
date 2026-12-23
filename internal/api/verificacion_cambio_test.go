package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// porQueRevertidoJig es un tronco ya en verde que revirtió @3 en @12.
func porQueRevertidoJig(op string, args map[string]any) (any, string) {
	switch op {
	case "verify_status":
		return map[string]any{"enabled": true, "mode": "manual", "tip": 12, "green": map[string]any{"tx": 12, "scope": "full", "time_ms": 1797865000000},
			"reverts": []any{map[string]any{"tx": 3, "revert_tx": 12, "agent": "claude-ana", "motive": "cambio", "summary": "rompe la salida",
				"tests": []string{"TestSalida"}, "recover": "jig reapply @3", "time_ms": 1797865682000}},
		}, ""
	case "show":
		return map[string]any{"tx": 3, "agent": "claude-ana", "motive": "cambio", "kind": map[string]any{"type": "land"},
			"server_saw": map[string]any{"reverted_by": 12},
			"links":      map[string]any{"in": []any{map[string]any{"tx": 13, "kind": "fixes", "agent": "claude-ana", "motive": "arreglo-de-la-salida"}}, "out": []any{}}}, ""
	case "tests":
		return map[string]any{"tx": 3, "tip": 12, "position": "reverted", "failed_in": map[string]any{"run_id": 7, "tip": 3},
			"failures": []any{map[string]any{"test": "TestSalida", "file": "salida_test.go", "line": 9}}}, ""
	case "runs":
		return map[string]any{"tip": 12, "runs": []any{map[string]any{"run_id": 7, "tip": 3, "ok": false, "finished_ms": 1797865682000,
			"output": "--- FAIL: TestSalida registro-de-aquella-corrida\n"}}}, ""
	}
	return nil, "InvalidArgument"
}

// Con el tronco ya en verde, el autor todavía lee qué falló, con su registro, y con qué @N se arregló.
func TestPorQueSeRevirtioUnCambio(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, porQueRevertidoJig)
	f.seedTrunk(t, f.priv, 12)
	f.botEnCerrado(t, "contributor")
	jh := jhDe(t, f.servidor(t), f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead))
	code, out := jh("verificacion", "por-que", "acme/cerrado", "--cambio", "@3")
	if code != 0 {
		t.Fatalf("por-que: %d %s", code, out)
	}
	for _, want := range []string{"REVERTIDO por @12", "rompe la salida", "TestSalida", "salida_test.go:9", "registro-de-aquella-corrida",
		"arreglo-de-la-salida", "jig reapply @3"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	token := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado/verification/why?change=no", token); code != 400 {
		t.Errorf("un change que no es número: %d %v", code, obj)
	}
}
