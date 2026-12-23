package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

// Con ref se busca en ese @N aunque no tenga índice; sin permiso no se resuelve nada.
func TestBusquedaDeCodigoEnUnCambio(t *testing.T) {
	f := setup(t)
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{
		{Agent: "ana", Motive: "crea", Task: "t1", Files: map[string]string{"a.txt": "aguja vieja\n"}},
		{Agent: "ana", Motive: "cambia", Task: "t2", Files: map[string]string{"a.txt": "hilo nuevo\n"}},
	}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	token := f.token(t, f.ana, f.ana, authz.ProjectRead)
	search := func(query string) (int, string) {
		code, obj, _ := f.send("GET", "/api/v1/search/code?"+query, token, "")
		raw, _ := json.Marshal(obj)
		return code, string(raw)
	}
	for _, ref := range []string{"1", "%401", "principal%401"} {
		code, raw := search("q=aguja+proyecto:acme/abierto&ref=" + ref)
		if code != 200 || !strings.Contains(raw, "aguja vieja") || !strings.Contains(raw, `"tx":1`) {
			t.Fatalf("ref=%s: %d %s", ref, code, raw)
		}
	}
	if code, raw := search("q=aguja+proyecto:acme/abierto&ref=punta"); code != 200 || strings.Contains(raw, "aguja vieja") {
		t.Fatalf("punta: %d %s", code, raw)
	}
	for _, bad := range []string{"q=aguja&ref=1", "q=aguja+proyecto:acme/abierto&ref=99", "q=aguja+proyecto:acme/abierto&ref=0", "q=aguja+proyecto:acme/abierto&ref=nada", "q=aguja+proyecto:acme/abierto&ref=principal%4099"} {
		if code, raw := search(bad); code != 422 {
			t.Fatalf("%s: %d %s", bad, code, raw)
		}
	}
	// Un proyecto que no se puede leer contesta como uno que no existe, también con un @N imposible.
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead)
	code, obj, _ := f.send("GET", "/api/v1/search/code?q=aguja+proyecto:acme/cerrado&ref=99", beto, "")
	if code != 200 || obj["searched"].(float64) != 0 {
		t.Fatalf("ajeno: %d %v", code, obj)
	}
}
