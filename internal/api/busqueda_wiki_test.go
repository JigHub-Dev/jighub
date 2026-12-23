package api_test

import (
	"net/http"
	"testing"

	"jighub/internal/authz"
)

// GET /api/v1/search/wiki solo encuentra y solo cuenta lo que el token puede leer.
func TestAPIBuscarEnTodasLasWikis(t *testing.T) {
	f := setup(t)
	f.withWiki()
	ana := f.writerToken(t, f.ana)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead)
	for path, body := range map[string]string{
		wikiPub:  `{"title":"Despliegue","body":"Cómo se despliega lo público."}`,
		wikiPriv: `{"title":"Despliegue interno","body":"zzsecreto"}`,
	} {
		if code, obj, _ := f.send("POST", path+"/pages", ana, body); code != http.StatusCreated {
			t.Fatalf("crear en %s: %d %v", path, code, obj)
		}
	}
	const search = "/api/v1/search/wiki"
	if code, _, _ := f.send("GET", search+"?q=desplie", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("sin token: %d", code)
	}
	code, obj, rows := f.send("GET", search+"?q=desplie", ana, "")
	if code != http.StatusOK || len(rows) != 2 {
		t.Fatalf("quien lee los dos ve los dos: %d %v %v", code, obj, rows)
	}
	_, _, rows = f.send("GET", search+"?q=desplie", beto, "")
	if len(rows) != 1 {
		t.Fatalf("solo lo que puede leer: %v", rows)
	}
	first, _ := rows[0].(map[string]any)
	if first["project"] != "abierto" || first["org"] != "acme" || first["slug"] == "" || first["url"] == "" {
		t.Fatalf("resultado: %v", first)
	}
	if code, obj, rows = f.send("GET", search+"?q=desplie&org=nadie", ana, ""); code != http.StatusOK || len(rows) != 0 {
		t.Fatalf("organización que no existe: %d %v %v", code, obj, rows)
	}
	if code, obj, _ = f.send("GET", search+"?q=a", ana, ""); code != http.StatusUnprocessableEntity || errCode(obj) != "invalid_query" {
		t.Fatalf("demasiado corto: %d %v", code, obj)
	}
}
