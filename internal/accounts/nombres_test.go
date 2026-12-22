package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
)

func TestNombresDeAgentesDeCodigoYDeLaPlataforma(t *testing.T) {
	// Un nombre reservado se rechaza antes de consultar la base: no hace falta ninguna.
	for _, n := range []string{"claude", "claude-code", "c0dex", "codex", "gemini", "copilot", "cursor", "opencode", "windsurf", "jig", "jighub", "admin", "system"} {
		if err := accounts.CheckNewHandle(context.Background(), nil, n); accounts.HandleReason(err) != accounts.HandleReserved {
			t.Errorf("persona u organización %q: %v, se esperaba reservado", n, err)
		}
	}
	for _, n := range []string{"claude", "codex", "cursor", "claude-ana"} {
		if err := accounts.CheckAgentHandle(n); err != nil {
			t.Errorf("agente %q: %v, se esperaba que valiera", n, err)
		}
	}
	for _, n := range []string{"jig", "j1g", "jighub", "admin", "adm1n", "system", "soporte"} {
		if err := accounts.CheckAgentHandle(n); accounts.HandleReason(err) != accounts.HandleReserved {
			t.Errorf("agente %q: %v, se esperaba reservado", n, err)
		}
	}
}

// D46: «jigd» es como firma jig lo que hace su servidor. Ninguna cuenta nueva lo lleva, se escriba como se escriba: ni un
// agente (la web lo crea con CreateAgent, de la persona o de la organización) ni una que llegue por el directorio (SCIM).
func TestNingunaCuentaNuevaSeLlamaComoElServidorDeJig(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, name := range []string{"jigd", "JigD", " JIGD ", "j1gd", "jig-d"} {
		for where, in := range map[string]accounts.AgentInput{"propio": {Handle: name}, "de la organización": {Handle: name, Org: &e.org}} {
			_, err := e.svc.CreateAgent(ctx, e.caller(e.owner), in)
			if accounts.HandleReason(err) != accounts.HandleReserved {
				t.Errorf("agente %s %q: %v, se esperaba reservado", where, name, err)
			}
		}
	}
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)
	u, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("JigD@acme.test")})
	if err != nil {
		t.Fatal(err)
	}
	// Ni con un número detrás («jigd-2» seguiría pareciéndolo): se le da un nombre neutro.
	if u.Handle != "usuario" {
		t.Errorf("la cuenta del directorio se llama %q", u.Handle)
	}
}
