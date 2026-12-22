package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

func TestReferenciasAutomaticasAPI(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.h = f.a
	const priv = "/api/v1/projects/acme/cerrado/autolinks" // ana lo mantiene; beto no tiene acceso
	const pub = "/api/v1/projects/acme/abierto/autolinks"  // ana solo colabora
	good := `{"prefix":"JIRA-","url_template":"https://ejemplo.atlassian.net/browse/JIRA-<num>"}`

	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	outsider := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectSettings)

	if code, _, _ := f.send("POST", priv, "", good); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, _, _ := f.send("POST", priv, reader, good); code != 403 {
		t.Fatalf("token sin project.settings: %d", code)
	}
	if code, _, _ := f.send("POST", priv, outsider, good); code != 404 {
		t.Fatalf("quien no lee el proyecto: %d", code)
	}
	if code, _, _ := f.send("POST", pub, admin, good); code != 403 {
		t.Fatalf("un colaborador: %d", code)
	}
	if code, _, _ := f.send("GET", pub, admin, ""); code != 403 {
		t.Fatalf("un colaborador las lista: %d", code)
	}
	for _, bad := range []string{
		`{"prefix":"JIRA-","url_template":"javascript:alert(<num>)"}`,
		`{"prefix":"JIRA-","url_template":"https://yo:clave@ejemplo.com/<num>"}`,
		`{"prefix":"<b>","url_template":"https://ejemplo.com/<num>"}`,
	} {
		if code, obj, _ := f.send("POST", priv, admin, bad); code != 400 {
			t.Fatalf("%s: %d %v", bad, code, obj)
		}
	}
	code, obj, _ := f.send("POST", priv, admin, good)
	if code != 201 {
		t.Fatalf("alta: %d %v", code, obj)
	}
	id, _ := obj["id"].(string)
	if code, _, _ := f.send("POST", priv, admin, good); code != 409 {
		t.Fatalf("prefijo repetido: %d", code)
	}
	if code, obj, _ := f.send("GET", priv, admin, ""); code != 200 || len(obj["data"].([]any)) != 1 {
		t.Fatalf("lista: %d %v", code, obj)
	}
	if code, _, _ := f.send("DELETE", priv+"/"+id, reader, ""); code != 403 {
		t.Fatalf("borrar sin permiso: %d", code)
	}
	if code, _, _ := f.send("DELETE", priv+"/"+id, admin, ""); code != 204 {
		t.Fatalf("borrar: %d", code)
	}
	if code, _, _ := f.send("DELETE", priv+"/"+id, admin, ""); code != 404 {
		t.Fatalf("borrar dos veces: %d", code)
	}
}
