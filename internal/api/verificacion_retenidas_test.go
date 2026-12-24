package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

func retenidasJig(op string, _ map[string]any) (any, string) {
	switch op {
	case "verify_status":
		return map[string]any{"enabled": true, "mode": "idle", "tip": 12, "unverified": 2,
			"untested": map[string]any{"reason": "no_runner", "since_ms": 1797865000000},
			"held": []any{map[string]any{"tx": 11, "agent": "bot", "tests": []string{"TestLogin"}, "said": []string{"solo un ejecutor lo vio"},
				"still_red": true, "time_ms": 1797865682000}},
			"reverts": []any{map[string]any{"tx": 9, "revert_tx": 10, "agent": "bot", "motive": "cambio", "recover": "jig reapply @9", "time_ms": 1797865000000}},
		}, ""
	case "show":
		return map[string]any{"tx": 11, "parent": 10, "kind": map[string]any{"type": "land"}, "agent": "bot", "motive": "cambio", "task": "t"}, ""
	}
	return nil, "InvalidArgument"
}

// Lo que la pantalla Verificación enseña y antes no se podía pedir: las sospechas sin revertir, por qué nadie prueba y cómo
// recuperar lo revertido. En un proyecto privado, quien no lo lee no ve nada.
func TestVerificacionDaRetenidasYSinProbar(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, retenidasJig)
	token := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead)
	f.botEnCerrado(t, "contributor")

	code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado/verification", token)
	if code != 200 {
		t.Fatalf("verification: %d %v", code, obj)
	}
	held, _ := obj["held"].([]any)
	if len(held) != 1 || held[0].(map[string]any)["tx"] != float64(11) || held[0].(map[string]any)["still_red"] != true {
		t.Errorf("held: %v", obj["held"])
	}
	if u, _ := obj["untested"].(map[string]any); u["reason"] != "no_runner" || u["since"] == nil {
		t.Errorf("untested: %v", obj["untested"])
	}
	if rv, _ := obj["reverts"].([]any); len(rv) != 1 || rv[0].(map[string]any)["recover"] != "jig reapply @9" {
		t.Errorf("reverts: %v", obj["reverts"])
	}
	for _, ruta := range []string{"/verification", "/verification/why"} {
		_, obj, _, _ := f.get("/api/v1/projects/acme/cerrado"+ruta, token)
		rv, _ := obj["reverts"].([]any)
		if len(rv) != 1 {
			t.Fatalf("%s: %v", ruta, obj)
		}
		como, _ := rv[0].(map[string]any)["recover_api"].(map[string]any)
		if como["method"] != "POST" || como["path"] != "/api/v1/projects/acme/cerrado/changes/10/revert" || como["jh"] != "jh revertir acme/cerrado @10" {
			t.Errorf("%s: recover_api %v", ruta, como)
		}
	}

	_, why, _, _ := f.get("/api/v1/projects/acme/cerrado/verification/why?change=11", token)
	if c, _ := why["change"].(map[string]any); c["state"] != "suspect" {
		t.Errorf("un retenido que sigue en rojo no está «sin verificar»: %v", why["change"])
	}

	base := f.servidor(t)
	jh := jhDe(t, base, token)
	for _, orden := range []string{"", "por-que"} {
		args := []string{"verificacion"}
		if orden != "" {
			args = append(args, orden)
		}
		code, out := jh(append(args, "acme/cerrado")...)
		if code != 0 {
			t.Fatalf("jh verificacion %s: %d %s", orden, code, out)
		}
		for _, want := range []string{"Sospechas", "@11", "solo un ejecutor lo vio", "jig reapply @9"} {
			if !strings.Contains(out, want) {
				t.Errorf("jh verificacion %s: falta %q en:\n%s", orden, want, out)
			}
		}
	}

	ajeno := jhDe(t, base, f.otroAgente(t))
	if code, out := ajeno("verificacion", "acme/cerrado"); code != 5 || strings.Contains(out, "Login") {
		t.Errorf("con un agente de otro dueño: %d %s", code, out)
	}
	if code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado/verification", ""); code != 404 {
		t.Errorf("anónimo en privado: %d %v", code, obj)
	}
}
