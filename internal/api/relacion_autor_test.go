package api_test

import (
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
