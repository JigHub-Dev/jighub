package api_test

import (
	"reflect"
	"strconv"
	"testing"

	"jighub/internal/authz"
)

func TestRelacionDeUnaCuentaConElProyecto(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	const ruta = "/api/v1/projects/acme/abierto/relations"

	code, obj, _, _ := f.get(ruta+"?user=nadie&user=nadie2", "")
	if code != 200 {
		t.Fatalf("un público se lee sin cuenta: %d %v", code, obj)
	}
	for _, row := range obj["data"].([]any) {
		if row.(map[string]any)["relation"] != "" {
			t.Errorf("de quien no existe no se dice nada: %v", row)
		}
	}
	for _, mala := range []string{"", "?user=ana&subject=otra/1", "?user=ana&subject=issue/x"} {
		if code, _, _, _ := f.get(ruta+mala, ""); code != 400 {
			t.Errorf("%q: %d", mala, code)
		}
	}
	if code, _, _, _ := f.get("/api/v1/projects/acme/cerrado/relations?user=ana", ""); code != 404 {
		t.Errorf("un privado no se ve sin cuenta: %d", code)
	}
}

// De un agente que no se ve en el proyecto ni aparece ante cualquiera, solo su responsable sabe de quién es.
func TestRelacionDeUnAgenteDiceDeQuienEsSoloAQuienPuedeSaberlo(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	const ruta = "/api/v1/projects/acme/abierto/relations?user=claude-ana"
	of := func(token string) any {
		code, obj, _, _ := f.get(ruta, token)
		if code != 200 {
			t.Fatalf("%d %v", code, obj)
		}
		return obj["data"].([]any)[0].(map[string]any)["agent_of"]
	}
	if got := of(""); got != nil {
		t.Errorf("sin cuenta no se cuenta de quién es: %v", got)
	}
	if got := of(f.token(t, f.ana, f.ana, authz.ProjectRead)); got != "ana" {
		t.Errorf("su responsable lo sabe: %v", got)
	}
}

// El detalle de un issue pedido con author_relation dice de su autor lo mismo que …/relations a la misma persona, y nada más.
func TestElIssueTraeLoDeSuAutorComoRelaciones(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	const base = "/api/v1/projects/acme/abierto"
	agente := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	code, obj, _ := f.send("POST", base+"/issues", agente, `{"title":"No arranca"}`)
	if code != 201 {
		t.Fatalf("%d %v", code, obj)
	}
	ruta := base + "/issues/" + strconv.Itoa(int(obj["number"].(float64)))
	if _, obj, _, _ = f.get(ruta, ""); obj["author_relation"] != nil {
		t.Errorf("sin pedirlo no va: %v", obj["author_relation"])
	}
	for _, token := range []string{"", f.token(t, f.ana, f.ana, authz.ProjectRead)} {
		code, issue, _, _ := f.get(ruta+"?author_relation=true", token)
		if code != 200 {
			t.Fatalf("%d %v", code, issue)
		}
		autor := issue["author"].(map[string]any)["handle"].(string)
		_, rel, _, _ := f.get(base+"/relations?user="+autor+"&subject=issue/"+strconv.Itoa(int(issue["number"].(float64))), token)
		if want := rel["data"].([]any)[0]; !reflect.DeepEqual(issue["author_relation"], want) {
			t.Errorf("con %q: %v, y en relations %v", token, issue["author_relation"], want)
		}
		if de := issue["author_relation"].(map[string]any)["agent_of"]; token != "" && de != "ana" {
			t.Errorf("su responsable lo sabe: %v", issue["author_relation"])
		}
	}
	if code, _, _, _ := f.get("/api/v1/projects/acme/cerrado/issues/1?author_relation=true", ""); code != 404 {
		t.Errorf("un privado no se ve sin cuenta: %d", code)
	}
}
