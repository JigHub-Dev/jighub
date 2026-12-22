package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// `human` y `until` van a jig; una fecha se convierte en los milisegundos del día entero. Un privado ajeno no responde.
func TestCambiosPorPersonaYFechas(t *testing.T) {
	f := setup(t)
	var seen map[string]any
	f.withToolsJig(t, func(op string, args map[string]any) (any, string) {
		if op != "log" {
			return nil, "InvalidArgument"
		}
		seen = args
		return map[string]any{"records": []any{}, "more": false, "next_before": nil}, ""
	})
	f.seedTrunk(t, f.priv, 2)
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead)
	base := "/api/v1/projects/acme/cerrado"

	code, obj, _, _ := f.get(base+"/changes?path=a.go&human=Ana&since=2026-01-01&until=2026-01-01", tok)
	if code != 200 || seen["human"] != "Ana" || seen["since"] != "1767225600000" || seen["until"] != "1767311999999" {
		t.Fatalf("a jig: %d %v %v", code, obj, seen)
	}
	// Sin ruta ni fechas, la persona se cruza aquí contra el índice.
	code, obj, arr, _ := f.get(base+"/changes?human=nadie", tok)
	if code != 200 || len(arr) != 0 {
		t.Fatalf("persona que no está: %d %v", code, obj)
	}

	seen = nil
	ajeno := f.token(t, f.beto, f.beto, authz.ProjectRead)
	for _, tk := range []string{"", ajeno} {
		if code, _, _, _ := f.get(base+"/changes?path=a.go&human=Ana&until=2026-01-01", tk); code == 200 || seen != nil {
			t.Fatalf("un ajeno no llega a jig: %d %v", code, seen)
		}
	}
}
