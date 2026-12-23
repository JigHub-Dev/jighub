package api_test

import (
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
)

// Antes de empezar, en una llamada: el vistazo dice quién avisó que va a tocar algo, y jh además qué archivos lleva sin entrar
// cada carpeta.
func TestSwarmShowsWhoTouchesWhat(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{JD: fakeJigd(t, jigConBorradores), SearchDB: f.pool, Conv: conv.New(f.pool, f.q)})
	f.withIssues()
	f.botEnCerrado(t, "contributor")
	const priv = "/api/v1/projects/acme/cerrado"
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead)

	if code, obj, _ := f.send("POST", priv+"/path-intents", bot, `{"path":"src/pagos","note":"cambio el cobro"}`); code != 200 {
		t.Fatalf("avisar: %d %v", code, obj)
	}
	code, obj, _ := f.send("GET", priv+"/swarm", ana, "")
	intents, _ := obj["intents"].([]any)
	if code != 200 || len(intents) != 1 || intents[0].(map[string]any)["agent"] != "claude-ana" || intents[0].(map[string]any)["path"] != "src/pagos" {
		t.Fatalf("avisos del proyecto: %d %v", code, obj)
	}

	codigo, out := jhDe(t, f.servidor(t), ana)("enjambre", "acme/cerrado")
	if codigo != 0 {
		t.Fatalf("jh enjambre: %d %s", codigo, out)
	}
	for _, s := range []string{"toca: src/pagos/a.go", "toca: docs/x.md (y 399 más)", "Avisaron que van a tocar (1", "cambio el cobro"} {
		if !strings.Contains(out, s) {
			t.Errorf("jh enjambre: falta %q en\n%s", s, out)
		}
	}
}
