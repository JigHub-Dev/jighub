package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

func TestRevisarCodeownersAPI(t *testing.T) {
	f := setup(t)
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1",
		Files: map[string]string{"CODEOWNERS": "* @ana\ndocs/ @nadie correo@ejemplo.com\nweb/ @acme/no-hay @nadie\n"}}}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	token := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, obj, _ := f.send("GET", "/api/v1/projects/acme/abierto/codeowners", token, "")
	if code != 200 || obj["rules"] != float64(3) || len(obj["ignored"].([]any)) != 1 {
		t.Fatalf("%d %v", code, obj)
	}
	unknown := obj["unknown_owners"].([]any)
	if len(unknown) != 2 {
		t.Fatalf("desconocidos: %v", unknown)
	}
	first := unknown[0].(map[string]any)
	if first["owner"] != "nadie" || len(first["lines"].([]any)) != 2 {
		t.Fatalf("nadie: %v", first)
	}
}

func TestRevisarCodeownersCobertura(t *testing.T) {
	f := setup(t)
	repo := func(name string) fakejigd.Repo {
		return fakejigd.Repo{Project: name, Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1", Files: map[string]string{
			"CODEOWNERS": "/docs/ @ana @beto\n/no-hay/ @ana\n", "docs/a.md": "a", "main.go": "package main\n"}}}}
	}
	fj := fakejigd.New(t, repo("cerrado"))
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	const url = "/api/v1/projects/acme/cerrado/codeowners?coverage=true"

	// Quien mantiene ve además quién no puede leer: beto no tiene rol en el privado.
	code, obj, _ := f.send("GET", url, f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings), "")
	if code != 200 || obj["access_checked"] != true {
		t.Fatalf("%d %v", code, obj)
	}
	shut := obj["no_access"].([]any)
	if len(shut) != 1 || shut[0].(map[string]any)["owner"] != "beto" {
		t.Fatalf("sin acceso: %v", shut)
	}
	cov := obj["coverage"].(map[string]any)
	if cov["files"] != float64(3) || cov["unowned_files"] != float64(2) || len(cov["dead_rules"].([]any)) != 1 {
		t.Fatalf("reparto: %v", cov)
	}

	// Sin permiso para ver los accesos no se dice nada de ellos.
	code, obj, _ = f.send("GET", url, f.token(t, f.ana, f.ana, authz.ProjectRead), "")
	if code != 200 || obj["access_checked"] != false || len(obj["no_access"].([]any)) != 0 {
		t.Fatalf("solo lectura: %d %v", code, obj)
	}
}
