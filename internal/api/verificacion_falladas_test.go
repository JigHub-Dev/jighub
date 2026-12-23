package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Con --todas salen también las pruebas que fallaron sin ser inestables, como el panel «Pruebas que han fallado».
func TestPruebasQueHanFallado(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, func(op string, _ map[string]any) (any, string) {
		if op != "verify_status" {
			return nil, "InvalidArgument"
		}
		return map[string]any{"enabled": true, "tip": 3, "test_history": []any{
			map[string]any{"test": "TestSiempreRoja", "fails": 2, "last_ms": 1797865682000},
			map[string]any{"test": "TestAVeces", "fails": 1, "flaky_passes": 1, "unstable": true, "last_ms": 1797865682000},
		}}, ""
	})
	f.botEnCerrado(t, "contributor")
	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead))

	code, out := jh("verificacion", "inestables", "acme/cerrado")
	if code != 0 || !strings.Contains(out, "TestAVeces") || strings.Contains(out, "TestSiempreRoja") {
		t.Fatalf("inestables: %d %s", code, out)
	}
	code, out = jh("verificacion", "inestables", "acme/cerrado", "--todas")
	if code != 0 || !strings.Contains(out, "TestAVeces") || !strings.Contains(out, "TestSiempreRoja") {
		t.Errorf("todas: %d %s", code, out)
	}
	ajeno := jhDe(t, base, f.otroAgente(t))
	if code, out := ajeno("verificacion", "inestables", "acme/cerrado", "--todas"); code != 5 || strings.Contains(out, "Test") {
		t.Errorf("con un agente de otro dueño: %d %s", code, out)
	}
}

// jig no entrega todas las que han fallado: una lista vacía no puede decir que no falló ninguna.
func TestPruebasQueHanFalladoVaciaNoAfirma(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, func(op string, _ map[string]any) (any, string) {
		if op != "verify_status" {
			return nil, "InvalidArgument"
		}
		return map[string]any{"enabled": true, "tip": 3, "test_history": []any{}}, ""
	})
	jh := jhDe(t, f.servidor(t), f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead))
	code, out := jh("verificacion", "inestables", "acme/cerrado", "--todas")
	if code != 0 || !strings.Contains(out, "solo guarda las que fallan seguidas") || strings.Contains(out, "Ninguna prueba ha fallado") {
		t.Errorf("todas, vacío: %d %s", code, out)
	}
}
