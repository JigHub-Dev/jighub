package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// «Qué le falta» a un @N: el reparo abierto y el verificador sin llegar salen en la misma respuesta, y por jh en frases.
func TestCambioFalta(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "verify_status":
			return map[string]any{"enabled": true, "tip": 3, "green": map[string]any{"tx": 1, "scope": "full", "time_ms": 1797865000000}}, ""
		case "show":
			return map[string]any{"tx": 3, "agent": "claude-ana", "motive": "cambio", "kind": map[string]any{"type": "land"}}, ""
		}
		return jigHandler(op, args)
	})
	f.seedTrunk(t, f.priv, 3)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.UserRead) // el reparo pide project.land
	const change = "/api/v1/projects/acme/cerrado/changes/3"
	if code, obj, _ := f.send("POST", change+"/reviews", ana, `{"state":"concern","body":"falta la prueba"}`); code != 201 {
		t.Fatalf("reparo: %d %v", code, obj)
	}
	code, obj, _, _ := f.get(change+"/missing", ana)
	if code != 200 || obj["verification"] != "pending" || obj["open_concerns"] != float64(1) {
		t.Fatalf("missing: %d %v", code, obj)
	}
	jh := jhDe(t, f.servidor(t), ana)
	rc, out := jh("cambio", "falta", "acme/cerrado", "@3")
	if rc != 0 {
		t.Fatalf("jh: %d %s", rc, out)
	}
	for _, want := range []string{"sin verificar", "verde hasta @1", "Reparos abiertos: 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
}

// Con la reversión automática apagada el culpable queda bajo sospecha, sin revertir: `jh cambio falta` remite igual a `por-que`.
func TestCambioFaltaRemiteAPorQueConElCambioBajoSospecha(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "verify_status":
			return map[string]any{"enabled": true, "tip": 3, "green": map[string]any{"tx": 1, "scope": "full", "time_ms": 1797865000000},
				"incident": map[string]any{"id": 1, "reason": "auto_revert_off", "green": 1, "tip": 3, "suspects": []int{3}, "tests": []string{"pkg::TestCobro"}}}, ""
		case "show":
			return map[string]any{"tx": 3, "agent": "claude-ana", "motive": "cambio", "kind": map[string]any{"type": "land"}}, ""
		}
		return jigHandler(op, args)
	})
	f.seedTrunk(t, f.priv, 3)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead)
	rc, out := jhDe(t, f.servidor(t), ana)("cambio", "falta", "acme/cerrado", "@3")
	if want := "verificacion por-que acme/cerrado --cambio @3."; rc != 0 || !strings.Contains(out, want) {
		t.Fatalf("jh: %d, falta %q en:\n%s", rc, want, out)
	}
}
