package api_test

// Importar issues de un CSV o de un repositorio público por la API: un agente puede lo que pueda quien responde por él.

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

const importar = "/api/v1/projects/acme/cerrado/issue-source-imports"

func conImportador(t *testing.T) (*fixture, *issueimport.Manager) {
	t.Helper()
	f := setup(t)
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	iss := issues.New(f.pool, f.q, c, l)
	f.a.SetIssues(api.IssueTools{Issues: iss, Conv: c, Labels: l})
	m := issueimport.NewManager(iss)
	f.a.SetIssueSources(api.IssueSourceTools{
		Manager: func() *issueimport.Manager { return m },
		Check:   func(uuid.UUID, uuid.UUID) func(context.Context) error { return nil },
	})
	if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	f.maintains(t, f.bot, f.priv)
	return f, m
}

func cuerpoCSV(csv, extra string) string {
	return `{"source":"csv","file":{"name":"x.csv","content":"` + base64.StdEncoding.EncodeToString([]byte(csv)) + `"}` + extra + `}`
}

func TestImportarCSVUnAgente(t *testing.T) {
	f, m := conImportador(t)
	tok := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	const csv = "Summary,Estado\nUno,open\nDos,closed\n"

	code, obj, _ := f.send("POST", importar+"/preview", tok, cuerpoCSV(csv, `,"columns":{"title":"Summary"}`))
	if code != 200 || obj["ready"] != float64(2) || obj["closed"] != float64(1) {
		t.Fatalf("vista previa: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", importar, tok, cuerpoCSV(csv, `,"columns":{"title":"Summary"}`))
	if code != 201 || obj["by"] != f.bot.Handle {
		t.Fatalf("arrancar: %d %v", code, obj)
	}
	id := obj["id"].(string)
	if !m.Wait(id, 30*time.Second) {
		t.Fatal("no terminó")
	}
	code, obj, _ = f.send("GET", importar+"/latest", tok, "")
	if code != 200 || obj["id"] != id || obj["state"] != "done" || obj["created"] != float64(2) {
		t.Fatalf("estado: %d %v", code, obj)
	}
	var n int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM audit_events WHERE action = 'issues.import.start' AND actor_kind = 'agent' AND actor_id = $1", f.bot.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("auditoría con el agente: %d %v", n, err)
	}
	// La de un proyecto no se ve desde otro.
	f.maintains(t, f.bot, f.pub)
	f.maintains(t, f.ana, f.pub) // el agente no pasa del rol de quien responde por él
	if code, _, _ := f.send("GET", "/api/v1/projects/acme/abierto/issue-source-imports/"+id, tok, ""); code != 404 {
		t.Errorf("desde otro proyecto: %d", code)
	}
}

func TestImportarSinPermisoYDeOtroDueno(t *testing.T) {
	f, _ := conImportador(t)
	body := cuerpoCSV("title\nUno\n", "")
	routes := [][3]string{{"POST", importar, body}, {"POST", importar + "/preview", body}, {"GET", importar + "/latest", ""}, {"DELETE", importar + "/latest", ""}}
	refused := func(que, token string, want ...int) {
		t.Helper()
		for _, x := range routes {
			code, obj, _ := f.send(x[0], x[1], token, x[2])
			ok := false
			for _, w := range want {
				ok = ok || code == w
			}
			if !ok {
				t.Errorf("%s, %s %s: %d %v", que, x[0], x[1], code, obj)
			}
		}
	}
	refused("token sin project.settings", f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand), 403)

	// Otro dueño: beto no mantiene ese proyecto, y su agente tampoco aunque se le dé el rol.
	other, err := f.acc.CreateAgent(context.Background(), f.caller(f.beto), accounts.AgentInput{Handle: "claude-beto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: other.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	f.maintains(t, other, f.priv)
	refused("agente de otro dueño", f.token(t, other, f.beto, authz.ProjectRead, authz.ProjectSettings), 403, 404)

	// El agente nunca pasa de quien responde por él.
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.ana.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	refused("responsable sin el rol", f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings), 403)
}

func TestImportarNoAdmiteTokenDelOrigen(t *testing.T) {
	f, m := conImportador(t)
	tok := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	code, obj, _ := f.send("POST", importar, tok, `{"source":"github","repo":"acme/app","token":"valor-de-prueba"}`)
	if code != 400 || errCode(obj) != "token_not_accepted" {
		t.Fatalf("con token: %d %v", code, obj)
	}
	// El «no» dice dónde lo hace una persona.
	if msg := fmt.Sprint(obj["error"]); !strings.Contains(msg, "https://hub.example.com/acme/cerrado/issues/importar") {
		t.Errorf("sin la dirección: %s", msg)
	}
	if _, started := m.Latest(f.priv.ID); started {
		t.Error("arrancó una importación")
	}
	// Tampoco dentro de la dirección, y no se repite en la respuesta.
	code, obj, _ = f.send("POST", importar, tok, `{"source":"github","repo":"https://ana:valor-de-prueba@github.com/acme/app"}`)
	if code != 400 || errCode(obj) != "token_not_accepted" || strings.Contains(fmt.Sprint(obj), "valor-de-prueba") {
		t.Fatalf("token en la dirección: %d %v", code, obj)
	}
	// Un servidor interno no se alcanza.
	code, obj, _ = f.send("POST", importar, tok, `{"source":"gitlab","server":"https://127.0.0.1:1","repo":"acme/app"}`)
	if code == 201 {
		t.Fatalf("red interna: %d %v", code, obj)
	}
}
