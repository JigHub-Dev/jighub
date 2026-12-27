package api_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"jighub/internal/authz"
)

// El motivo y la tarea de lo retenido salen con las claves tapadas en la lista de aprobaciones y al retomar, también a un miembro.
func TestListaDeRetenidosYRetomarConClavesTapadas(t *testing.T) {
	f := setup(t)
	clave := "ghp_" + strings.Repeat("a1B2c3", 6) // inventada; se arma aquí para no dejarla escrita
	f.withToolsJig(t, func(op string, _ map[string]any) (any, string) {
		switch op {
		case "approvals":
			return map[string]any{"approvals": []any{map[string]any{"id": "A1", "state": "pending", "agent": "carril",
				"motive": "conecta con " + clave, "task": "rotar " + clave, "created_unix_ms": time.Now().UnixMilli(),
				"responsible": map[string]any{"id": "user:" + f.ana.ID.String()}, "paths": []any{}, "reasons": []any{}}}}, ""
		case "trunks":
			return map[string]any{"trunks": []any{}}, ""
		case "folders":
			return map[string]any{"folders": []any{}}, ""
		}
		return nil, "InvalidArgument"
	})
	f.withIssues() // sin los issues, retomar contesta 503
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead)

	// El jigd de prueba da la misma A1 en los dos proyectos, así que al retomar sale una por cada uno.
	for path, want := range map[string]struct {
		field string
		n     int
	}{"/api/v1/projects/acme/cerrado/approvals": {"data", 1}, "/api/v1/user/resume?agent=carril": {"held", 2}} {
		code, obj, _ := f.send("GET", path, tok, "")
		list, _ := obj[want.field].([]any)
		if code != 200 || len(list) != want.n {
			t.Fatalf("%s: %d %v", path, code, obj)
		}
		body, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body), clave) || !strings.Contains(string(body), "conecta con ") {
			t.Errorf("%s: el motivo o la tarea no salen tapados: %s", path, body)
		}
	}
}
