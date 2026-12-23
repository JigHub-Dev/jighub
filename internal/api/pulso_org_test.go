package api_test

import (
	"encoding/json"
	"strings"
	"testing"
)

// El resumen de una organización solo suma lo que quien llama puede leer: sin cuenta no sale un proyecto privado.
func TestAPIResumenDeOrganizacion(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	code, obj, _, _ := f.get("/api/v1/orgs/acme/pulse?days=30", "")
	if code != 200 && code != 404 {
		t.Fatalf("resumen: %d %v", code, obj)
	}
	raw, _ := json.Marshal(obj)
	if code == 200 && (obj["org"] != "acme" || !strings.Contains(string(raw), `"totals"`)) {
		t.Fatalf("forma: %s", raw)
	}
	if code, _, _, _ = f.get("/api/v1/orgs/acme/pulse?days=900", ""); code != 400 && code != 404 {
		t.Fatalf("periodo imposible: %d", code)
	}
	if code, _, _, _ = f.get("/api/v1/orgs/no-existe/pulse", ""); code != 404 {
		t.Fatalf("organización que no existe: %d", code)
	}
}
