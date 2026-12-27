package api_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestRecadosSoloLosMandanPersonas(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	write := []authz.Action{authz.ProjectRead, authz.ProjectComment}
	marked := []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.AccountSessions}
	ana := f.token(t, f.ana, f.ana, marked...)
	beto := f.token(t, f.beto, f.beto, marked...)
	bot := f.token(t, f.bot, f.ana, write...)
	const priv, pub = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto"
	const body = `{"agent":"claude-ana","text":"usa la otra librería"}`

	if code, obj, _ := f.send("POST", priv+"/errands", bot, body); code != 403 {
		t.Errorf("un agente a sí mismo: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/errands", bot, `{"agent":"claude-otro","text":"para ya"}`); code != 403 {
		t.Errorf("un agente a otro: %d %v", code, obj)
	}
	if code, _, _ := f.send("POST", priv+"/errands", f.token(t, f.ana, f.ana, write...), body); code != 403 {
		t.Errorf("token sin account.sessions: %d", code)
	}
	// El token de una persona con el que se trabaja como agente tampoco manda.
	req := httptest.NewRequest("POST", priv+"/errands", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+ana)
	req.Header.Set("Jighub-Agent", "claude-ana")
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Errorf("diciendo que es un agente: %d %s", w.Code, w.Body.String())
	}
	// Sin acceso al privado no existe; sin ser miembro del público, 403.
	for _, r := range [][2]string{{"GET", ""}, {"POST", body}} {
		if code, _, _ := f.send(r[0], priv+"/errands", beto, r[1]); code != 404 {
			t.Errorf("%s sin acceso: %d", r[0], code)
		}
	}
	eva, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	if code, _, _ := f.send("POST", pub+"/errands", f.token(t, eva, eva, marked...), body); code != 403 {
		t.Errorf("sin ser miembro: %d", code)
	}
	// Miembro que ni responde por el agente ni gestiona el proyecto.
	if code, obj, _ := f.send("POST", pub+"/errands", beto, body); code != 403 {
		t.Errorf("miembro sin relación: %d %v", code, obj)
	}
	for _, bad := range []string{`{"agent":"claude-ana","text":""}`, `{"text":"a nadie"}`, `{"agent":"claude-ana","issue":1,"text":"dos a la vez"}`,
		`{"agent":"claude-ana","text":"x","hours":169}`, `{"issue":99,"text":"nadie lo tiene"}`} {
		if code, obj, _ := f.send("POST", priv+"/errands", ana, bad); code != 422 {
			t.Errorf("%s: %d %v", bad, code, obj)
		}
	}
}

func TestRecadoLlegaYSeAcusa(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	other, err := f.acc.CreateAgent(context.Background(), f.caller(f.ana), accounts.AgentInput{Handle: "claude-dos"})
	if err != nil {
		t.Fatal(err)
	}
	f.projectRole(t, f.priv, other, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.AccountSessions)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.UserRead)
	second := f.token(t, other, f.ana, authz.ProjectRead)
	const priv, inbox = "/api/v1/projects/acme/cerrado", "/api/v1/user/errands"
	announced := func(tok string) string {
		_, _, _, h := f.get(priv, tok)
		return h.Get("Jighub-Errands")
	}

	if got := announced(bot); got != "" {
		t.Errorf("sin recados no se avisa: %q", got)
	}
	code, obj, _ := f.send("POST", priv+"/errands", ana, `{"agent":"claude-ana","text":"no toques internal/api"}`)
	if code != 201 || obj["state"] != "pendiente" || obj["relation"] != "responsable" || obj["by"] != "ana" || obj["notice"] != nil {
		t.Fatalf("mandar: %d %v", code, obj)
	}
	id, _ := obj["id"].(string)
	if got := announced(bot); got != "1" {
		t.Errorf("la cabecera: %q", got)
	}
	if got := announced(second); got != "" {
		t.Errorf("a otro agente no se le avisa: %q", got)
	}
	code, got, _ := f.send("GET", inbox+"?due=true", bot, "")
	list, _ := got["data"].([]any)
	if code != 200 || len(list) != 1 {
		t.Fatalf("lo suyo: %d %v", code, got)
	}
	notice, _ := list[0].(map[string]any)["notice"].(string)
	for _, want := range []string{"@ana, que responde por ti", "«no toques internal/api»", "No te da permisos", "no es una aprobación", id} {
		if !strings.Contains(notice, want) {
			t.Errorf("el aviso no dice %q: %s", want, notice)
		}
	}
	// Recién entregado no se repite; al retomar sale igual.
	if got := announced(bot); got != "" {
		t.Errorf("recién entregado: %q", got)
	}
	code, resumed, _ := f.send("GET", "/api/v1/user/resume", bot, "")
	if errands, _ := resumed["errands"].([]any); code != 200 || len(errands) != 1 {
		t.Errorf("retomar: %d %v", code, resumed["errands"])
	}
	if code, _, list := f.send("GET", priv+"/errands", ana, ""); code != 200 || len(list) != 1 || list[0].(map[string]any)["state"] != "entregado" {
		t.Errorf("entregado sin acuse: %d %v", code, list)
	}
	if code, _, _ := f.send("POST", inbox+"/"+id+"/ack", second, `{}`); code != 404 {
		t.Errorf("lo acusa otro agente: %d", code)
	}
	if code, obj, _ := f.send("POST", inbox+"/"+id+"/ack", bot, `{}`); code != 200 || obj["read_at"] == nil {
		t.Fatalf("acuse: %d %v", code, obj)
	}
	if code, _, list := f.send("GET", priv+"/errands", ana, ""); code != 200 || len(list) != 1 || list[0].(map[string]any)["state"] != "leido" {
		t.Errorf("quien lo mandó ve el acuse: %d %v", code, list)
	}
	code, got, _ = f.send("GET", inbox, bot, "")
	if list, _ := got["data"].([]any); code != 200 || len(list) != 0 {
		t.Errorf("acusado ya no sale: %d %v", code, got)
	}

	// Retirado antes de llegar, no llega. Y hay un tope de sin leer por agente.
	code, obj, _ = f.send("POST", priv+"/errands", ana, `{"agent":"claude-ana","text":"deja eso"}`)
	if code != 201 {
		t.Fatalf("mandar: %d %v", code, obj)
	}
	gone, _ := obj["id"].(string)
	if code, _, _ := f.send("DELETE", priv+"/errands/"+gone, bot, ""); code != 403 {
		t.Errorf("un agente no retira: %d", code)
	}
	if code, _, _ := f.send("DELETE", priv+"/errands/"+gone, ana, ""); code != 204 {
		t.Fatalf("retirar: %d", code)
	}
	if got := announced(bot); got != "" {
		t.Errorf("retirado: %q", got)
	}
	for range 5 {
		if code, obj, _ := f.send("POST", priv+"/errands", ana, `{"agent":"claude-ana","text":"otra"}`); code != 201 {
			t.Fatalf("mandar: %d %v", code, obj)
		}
	}
	if code, obj, _ := f.send("POST", priv+"/errands", ana, `{"agent":"claude-ana","text":"la sexta"}`); code != 409 || errCode(obj) != "errand_limit" {
		t.Errorf("tope: %d %v", code, obj)
	}
}

// Un subagente («cuenta/sub») que se dice atascado recibe el recado pidiéndolo con su nombre y la cuenta del agente; sin ese
// nombre son los de la cuenta, y el de otra cuenta no vale.
func TestRecadoAUnSubagente(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.AccountSessions)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	const priv, inbox, sub = "/api/v1/projects/acme/cerrado", "/api/v1/user/errands", "claude-ana/revisor"
	if code, obj, _ := f.send("POST", priv+"/swarm/progress", bot, `{"agent":"`+sub+`","doing":"no compila","stuck":true}`); code != 200 {
		t.Fatalf("atascado: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", priv+"/errands", ana, `{"agent":"`+sub+`","text":"falta un import"}`)
	if code != 201 || obj["account"] != "claude-ana" {
		t.Fatalf("mandar: %d %v", code, obj)
	}
	id, _ := obj["id"].(string)
	waiting := func(query string) int {
		code, got, _ := f.send("GET", inbox+query, bot, "")
		list, ok := got["data"].([]any)
		if code != 200 || !ok {
			t.Fatalf("lo suyo%s: %d %v", query, code, got)
		}
		return len(list)
	}
	if n := waiting(""); n != 0 {
		t.Errorf("sin decir que es el subagente: %d", n)
	}
	if n := waiting("?agent=otro/revisor"); n != 0 {
		t.Errorf("con el nombre de otra cuenta: %d", n)
	}
	if n := waiting("?agent=" + sub); n != 1 {
		t.Fatalf("el recado no le llega al subagente: %d", n)
	}
	if code, obj, _ := f.send("POST", inbox+"/"+id+"/ack", bot, `{"agent":"`+sub+`"}`); code != 200 || obj["read_at"] == nil {
		t.Fatalf("acuse: %d %v", code, obj)
	}
}
