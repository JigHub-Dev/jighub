package api_test

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// «Qué puedo hacer aquí» cuenta los permisos que hay, con el token que llama, y no da ninguno.
func TestQuePuedoHacerAqui(t *testing.T) {
	f := setup(t)
	f.botEnCerrado(t, "contributor")
	path := "/api/v1/projects/acme/cerrado/what-can-i-do"
	read := func(token string) (can []string, cannot map[string]string, body map[string]any) {
		t.Helper()
		code, body, _, _ := f.get(path, token)
		if code != 200 {
			t.Fatalf("%d %v", code, body)
		}
		for _, x := range body["can"].([]any) {
			can = append(can, x.(map[string]any)["permission"].(string))
		}
		cannot = map[string]string{}
		for _, x := range body["cannot"].([]any) {
			d := x.(map[string]any)
			cannot[d["permission"].(string)] = d["reason"].(string)
		}
		return can, cannot, body
	}

	can, cannot, body := read(f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead))
	if !slices.Contains(can, "project.land") || slices.Contains(can, "project.comment") {
		t.Errorf("puede: %v", can)
	}
	if cannot["project.comment"] != "token_permission" {
		t.Errorf("lo que falta en el token: %v", cannot)
	}
	if body["role"] != "contributor" || body["you"] == nil {
		t.Errorf("quién y con qué rol: %v", body)
	}
	people := body["people_only"].([]any)
	if len(people) == 0 {
		t.Error("falta lo que solo hace una persona")
	}
	for _, x := range people {
		if strings.Contains(x.(string), "quién los ve") {
			t.Errorf("la visibilidad puede ir marcada en un token de agente: %v", x)
		}
	}

	// Sin user.read no dice quién eres; el resto sale igual.
	_, _, body = read(f.token(t, f.bot, f.ana, authz.ProjectRead))
	if body["you"] != nil {
		t.Errorf("sin user.read: %v", body["you"])
	}

	// El agente de otro dueño no alcanza el proyecto privado.
	if code, _, _, _ := f.get(path, f.otroAgente(t)); code != 404 {
		t.Errorf("agente ajeno: %d", code)
	}

	jh := jhDe(t, f.servidor(t), f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead))
	code, out := jh("que-puedo", "acme/cerrado")
	if code != 0 || !strings.Contains(out, "Puedes entrar cambios") || !strings.Contains(out, "Solo puede una persona:") {
		t.Errorf("jh que-puedo: %d %s", code, out)
	}
}
