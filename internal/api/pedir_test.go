package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// El «no» de lo que decide una persona le dice a un agente cómo dejar la petición, solo donde puede preguntar.
func TestElNoDePersonaDiceComoPedirlo(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	const priv, pub = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto"
	no := func(path, token string) (string, map[string]any) {
		t.Helper()
		code, obj, _ := f.send("PUT", path, token, `{}`)
		if code != 403 {
			t.Fatalf("%s: %d %v", path, code, obj)
		}
		e, _ := obj["error"].(map[string]any)
		msg, _ := e["message"].(string)
		d, _ := e["details"].(map[string]any)
		ask, _ := d["ask"].(map[string]any)
		return msg, ask
	}

	// Por permiso: va junto a lo que ya decía `details`, con el issue adjunto.
	msg, ask := no(priv+"/issues/7/queue", bot)
	if ask["url"] != "https://hub.example.com/acme/cerrado/preguntas" || ask["path"] != priv+"/questions" || ask["issue"] != float64(7) ||
		ask["mcp"] != "ask_question project=acme/cerrado issue=7" || !strings.Contains(msg, "jh preguntar acme/cerrado --texto … --issue 7") {
		t.Fatalf("sin permiso: %q %v", msg, ask)
	}

	// «Lo hace una persona», tenga el permiso que tenga.
	f.projectRole(t, f.priv, f.bot, "maintainer")
	boss := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	if msg, ask := no(priv+"/issues/7/queue", boss); ask == nil || !strings.Contains(msg, "ask_question project=acme/cerrado") {
		t.Fatalf("de personas: %q %v", msg, ask)
	}

	// A una persona, a quien no es miembro y a un token que no puede preguntar, nada.
	for who, x := range map[string][2]string{
		"persona":      {priv + "/issues/7/queue", f.token(t, f.ana, f.ana, authz.ProjectRead)},
		"no miembro":   {pub + "/issues/7/queue", bot},
		"solo lectura": {priv + "/issues/7/queue", f.token(t, f.bot, f.ana, authz.ProjectRead)},
	} {
		if msg, ask := no(x[0], x[1]); ask != nil || strings.Contains(msg, "Déjaselo pedido") {
			t.Errorf("%s: %q %v", who, msg, ask)
		}
	}
}
