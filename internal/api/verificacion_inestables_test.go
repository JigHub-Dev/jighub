package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

func inestablesJig(op string, _ map[string]any) (any, string) {
	if op != "verify_status" {
		return nil, "InvalidArgument"
	}
	return map[string]any{"enabled": true, "mode": "manual", "tip": 12, "test_history": []any{
		map[string]any{"test": "TestSiempreRota", "fails": 9, "flaky_passes": 0, "consecutive": 9, "last_ms": 1797865682000, "unstable": false},
		map[string]any{"test": "TestReintento", "fails": 1, "flaky_passes": 2, "last_ms": 1797865682000, "unstable": false},
		map[string]any{"test": "TestAzar", "fails": 3, "flaky_passes": 0, "last_ms": 1797865682000, "unstable": true},
	}}, ""
}

// Las pruebas inestables salen primero las que jig marca; la que falla siempre no es inestable; quien no lee el proyecto no ve nada.
func TestPruebasInestables(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, inestablesJig)

	code, obj, arr, _ := f.get("/api/v1/projects/acme/abierto/verification/flaky-tests", "")
	if code != 200 || len(arr) != 2 || slugs(arr, "test")[0] != "TestAzar" || slugs(arr, "test")[1] != "TestReintento" {
		t.Fatalf("inestables: %d %v %v", code, obj, arr)
	}
	if first := arr[0].(map[string]any); first["fails"] != float64(3) || first["last_failed_at"] == nil {
		t.Errorf("cuántas veces y la última: %v", first)
	}

	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead))
	code, out := jh("verificacion", "inestables", "acme/cerrado")
	if code != 0 || !strings.Contains(out, "TestReintento") || !strings.Contains(out, "pasó al reintentar 2") || strings.Contains(out, "TestSiempreRota") {
		t.Errorf("jh: %d %s", code, out)
	}

	ajeno := jhDe(t, base, f.otroAgente(t))
	if code, out := ajeno("verificacion", "inestables", "acme/cerrado"); code != 5 || strings.Contains(out, "TestAzar") {
		t.Errorf("con un agente de otro dueño: %d %s", code, out)
	}
	if code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado/verification/flaky-tests", ""); code != 404 {
		t.Errorf("anónimo en privado: %d %v", code, obj)
	}
}
