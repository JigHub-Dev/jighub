package api_test

import (
	"testing"

	"jighub/internal/authz"
)

func TestAPIDestacarYObservar(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	p := "/api/v1/projects/acme/abierto"
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead, authz.UserCommunity)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead, authz.UserCommunity)
	sinPermiso := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.UserRead)

	if code, obj, _ := f.send("PUT", p+"/star", sinPermiso, ""); code != 403 {
		t.Fatalf("sin user.community no se destaca: %d %v", code, obj)
	}
	code, obj, _ := f.send("PUT", p+"/star", ana, "")
	if code != 200 || obj["starred"] != true || obj["stars"] != float64(1) {
		t.Fatalf("destacar: %d %v", code, obj)
	}
	if code, _, arr, _ := f.get("/api/v1/user/stars", ana); code != 200 || len(arr) != 1 {
		t.Fatalf("lista de destacados: %d %v", code, arr)
	}
	for q, want := range map[string]int{"ABIER": 1, "acme/abi": 1, "nada-parecido": 0, "%25": 0} {
		if code, _, arr, _ := f.get("/api/v1/user/stars?q="+q, ana); code != 200 || len(arr) != want {
			t.Fatalf("buscar %q entre los destacados: %d %v", q, code, arr)
		}
	}
	if code, obj, _ := f.send("PUT", "/api/v1/projects/acme/cerrado/star", sinPermiso, ""); code != 404 {
		t.Fatalf("lo que no se puede leer no existe: %d %v", code, obj)
	}
	code, obj, _ = f.send("DELETE", p+"/star", ana, "")
	if code != 200 || obj["starred"] != false || obj["stars"] != float64(0) {
		t.Fatalf("quitar: %d %v", code, obj)
	}

	code, obj, _ = f.send("PUT", p+"/watch", ana, `{"level":"excepciones"}`)
	if code != 200 || obj["watching"] != true || obj["level"] != "excepciones" {
		t.Fatalf("observar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", p+"/watch", ana, `{"level":"a veces"}`); code != 422 {
		t.Fatalf("nivel desconocido: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", p+"/watch", bot, `{"level":"todo"}`); code != 403 {
		t.Fatalf("un agente no observa: %d %v", code, obj)
	}
	code, obj, _ = f.send("DELETE", p+"/watch", ana, "")
	if code != 200 || obj["watching"] != false {
		t.Fatalf("dejar de observar: %d %v", code, obj)
	}
}

func TestAPISeguirPerfilesExplorarYTemas(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	ana := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserCommunity)

	code, obj, _ := f.send("PUT", "/api/v1/users/beto/follow", ana, "")
	if code != 200 || obj["following"] != true || obj["followers"] != float64(1) {
		t.Fatalf("seguir: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", "/api/v1/users/ana/follow", ana, ""); code != 422 {
		t.Fatalf("seguirse a sí misma: %d %v", code, obj)
	}
	code, obj, _, _ = f.get("/api/v1/users/ana", "")
	if code != 200 {
		t.Fatalf("perfil de ana: %d %v", code, obj)
	}
	for _, k := range []string{"links", "pins", "agents", "organizations", "badges"} {
		if _, is := obj[k].([]any); !is {
			t.Errorf("el perfil público trae %s como lista: %v", k, obj[k])
		}
	}
	for _, a := range obj["agents"].([]any) {
		if h := a.(map[string]any)["handle"]; h == "claude-ana" {
			t.Errorf("un agente sin publicar no sale a quien mira sin cuenta: %v", obj["agents"])
		}
	}
	code, obj, _, _ = f.get("/api/v1/users/beto", "")
	if code != 200 || obj["handle"] != "beto" || obj["followers"] != float64(1) {
		t.Fatalf("perfil anónimo: %d %v", code, obj)
	}
	if _, has := obj["following"]; has {
		t.Fatal("sin token no se dice si sigues")
	}
	if code, obj, _, _ := f.get("/api/v1/users/beto", ana); code != 200 || obj["following"] != true {
		t.Fatalf("perfil con token: %d %v", code, obj)
	}
	// El perfil de un agente no es público salvo que su responsable lo active.
	if code, _, _, _ := f.get("/api/v1/users/claude-ana", ""); code != 404 {
		t.Fatalf("agente sin publicar: %d", code)
	}
	if code, _, _, _ := f.get("/api/v1/users/claude-ana", ana); code != 200 {
		t.Fatalf("su responsable sí lo ve: %d", code)
	}

	code, obj, _ = f.send("PUT", "/api/v1/orgs/acme/follow", ana, "")
	if code != 200 || obj["kind"] != "org" || obj["following"] != true {
		t.Fatalf("seguir a la organización: %d %v", code, obj)
	}
	code, obj, _, _ = f.get("/api/v1/orgs/acme/profile", "")
	if code != 200 || obj["followers"] != float64(1) || obj["projects"] != float64(1) {
		t.Fatalf("perfil de organización: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", "/api/v1/orgs/acme/follow", ana, ""); code != 200 || obj["following"] != false {
		t.Fatalf("dejar de seguir: %d %v", code, obj)
	}

	for _, path := range []string{"/api/v1/explore", "/api/v1/explore?orden=nuevos&lenguaje=Go&verde=1", "/api/v1/explore?orden=semana", "/api/v1/topics"} {
		if code, obj, _, _ := f.get(path, ""); code != 200 {
			t.Fatalf("%s: %d %v", path, code, obj)
		}
	}
}

func TestAPIPerfilDiceSiTeSigue(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead, authz.UserCommunity)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.UserRead, authz.UserCommunity)
	if code, obj, _, _ := f.get("/api/v1/users/beto", ana); code != 200 || obj["follows_you"] != false {
		t.Fatalf("sin seguir: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", "/api/v1/users/ana/follow", beto, ""); code != 200 {
		t.Fatalf("seguir: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get("/api/v1/users/beto", ana); code != 200 || obj["follows_you"] != true || obj["following"] != false {
		t.Fatalf("te sigue: %d %v", code, obj)
	}
	for who, token := range map[string]string{"en el propio perfil": beto, "sin token": ""} {
		code, obj, _, _ := f.get("/api/v1/users/beto", token)
		if _, has := obj["follows_you"]; has || code != 200 {
			t.Errorf("%s no viene follows_you: %d %v", who, code, obj)
		}
	}
}
