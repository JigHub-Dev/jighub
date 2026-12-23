package api_test

// Por la API, MCP y jh: un agente no decide por una persona en el borrador ni en la cadena, y lo suyo y la persona siguen pudiendo.

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

func TestUnAgenteNoDecideElBorradorNiLaCadenaDeUnaPersonaPorNingunaVia(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	for u, role := range map[*store.User]string{&f.ana: "maintainer", &f.bot: "maintainer"} {
		if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	// Los dos con permiso de unir: así llegan a la regla y no los para antes el «no es tuya».
	perms := []authz.Action{authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand, authz.UserRead}
	persona, agente := f.token(t, f.ana, f.ana, perms...), f.token(t, f.bot, f.ana, perms...)
	base := f.servidor(t)
	jhPersona, jhAgente := jhDe(t, base, persona), jhDe(t, base, agente)
	mcpAgente := f.mcpReal(t, agente)

	const ruta = "/api/v1/projects/acme/abierto/proposals"
	abrir := func(token, path, extra string) {
		t.Helper()
		body := `{"title":"` + path + `","base_tx":1,"files":[{"path":"` + path + `","content":"a\n"}]` + extra + `}`
		if code, o, _ := f.send("POST", ruta, token, body); code != http.StatusCreated {
			t.Fatalf("abrir %s: %d %v", path, code, o)
		}
	}
	jh := func(quien func(...string) (int, string), args ...string) {
		t.Helper()
		if code, out := quien(args...); code != 0 {
			t.Fatalf("jh %v: %d %s", args, code, out)
		}
	}
	negado := func(number, who string) {
		t.Helper()
		quien := []string{"@" + who, "que esa persona, o alguien con permiso, la marque lista"}
		code, o, _ := f.send("POST", ruta+"/"+number+"/ready", agente, "")
		said, _ := o["error"].(map[string]any)["message"].(string)
		if code != http.StatusForbidden {
			t.Fatalf("API, #%s: %d %v", number, code, o)
		}
		mcpSaid, failed := mcpAgente("set_proposal_state", map[string]any{"project": "acme/abierto", "proposal": map[string]int{"1": 1, "2": 2}[number], "action": "ready"})
		if !failed {
			t.Fatalf("MCP, #%s: %s", number, mcpSaid)
		}
		jhCode, jhSaid := jhAgente("propuesta", "listo", "acme/abierto", number)
		if jhCode == 0 {
			t.Fatalf("jh, #%s: %s", number, jhSaid)
		}
		for _, text := range []string{said, mcpSaid, jhSaid} {
			for _, want := range quien {
				if !strings.Contains(text, want) {
					t.Errorf("#%s: la negativa no dice %q: %s", number, want, text)
				}
			}
		}
	}

	// #1: la deja en borrador una persona. El agente no la suelta por ninguna vía; la persona, con su jh, sí.
	abrir(persona, "uno.txt", `,"draft":true`)
	negado("1", "ana")
	jh(jhPersona, "propuesta", "listo", "acme/abierto", "1")

	// #2: borrador del propio agente. Lo marca listo él; si luego lo frena una persona, ya no.
	abrir(agente, "dos.txt", `,"draft":true`)
	jh(jhAgente, "propuesta", "listo", "acme/abierto", "2")
	jh(jhAgente, "propuesta", "borrador", "acme/abierto", "2")
	if out, failed := mcpAgente("set_proposal_state", map[string]any{"project": "acme/abierto", "proposal": 2, "action": "ready"}); failed {
		t.Fatalf("MCP, la suya: %s", out)
	}
	if code, o, _ := f.send("POST", ruta+"/2/draft", agente, ""); code != http.StatusOK {
		t.Fatalf("API, borrador: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", ruta+"/2/ready", agente, ""); code != http.StatusOK {
		t.Fatalf("API, la suya: %d %v", code, o)
	}
	jh(jhPersona, "propuesta", "borrador", "acme/abierto", "2")
	negado("2", "ana")
	jh(jhPersona, "propuesta", "listo", "acme/abierto", "2")

	// Cadenas: #3←#4 de la persona, #5←#6 del agente. Con la de abajo cerrada, el agente saca la suya y no la de la persona.
	abrir(persona, "tres.txt", "")
	abrir(persona, "cuatro.txt", `,"on":3`)
	abrir(agente, "cinco.txt", "")
	abrir(agente, "seis.txt", `,"on":5`)
	jh(jhPersona, "propuesta", "cerrar", "acme/abierto", "3")
	jh(jhPersona, "propuesta", "cerrar", "acme/abierto", "5")
	sacar := []string{"propuesta", "desencadenar", "acme/abierto", "4", "--de", "1"}
	if code, o, _ := f.send("POST", ruta+"/4/unstack", agente, `{"version":1}`); code != http.StatusForbidden {
		t.Fatalf("API, sacar la de una persona: %d %v", code, o)
	}
	if code, out := jhAgente(sacar...); code == 0 {
		t.Fatalf("jh, sacar la de una persona: %s", out)
	}
	if out, failed := mcpAgente("rebase_proposal", map[string]any{"project": "acme/abierto", "proposal": 4, "version": 1, "unstack": true}); !failed {
		t.Fatalf("MCP, sacar la de una persona: %s", out)
	}
	jh(jhAgente, "propuesta", "desencadenar", "acme/abierto", "6", "--de", "1")
	jh(jhPersona, sacar...)
}
