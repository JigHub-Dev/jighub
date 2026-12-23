package web_test

// La bitácora de un agente atribuye la auditoría por el identificador del proyecto, no por su nombre: lo de un proyecto borrado
// no sale bajo otro con su nombre, y lo de uno renombrado o traspasado sigue saliendo. Se mira por web, API, `jh` y MCP.

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/terminal"
	"jighub/internal/tokens"
)

func TestLaBitacoraNoCruzaProyectosPorElNombre(t *testing.T) {
	e := newEnv(t)
	e.login(t) // ana, dueña de «equipo»
	ctx := context.Background()
	org := mustOrg(t, e)
	ana := mustUser(t, e, "ana")
	// beto responde por el agente y no es miembro: de «equipo» solo lee lo público.
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	robot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "Robot", ResponsibleUserID: &beto.ID, CreatedBy: &beto.ID})
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pl.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	project := func(slug, visibility string) store.Project {
		t.Helper()
		p, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	older := func(p store.Project) {
		exec(`UPDATE projects SET created_at = now() - interval '5 hours' WHERE id = $1`, p.ID)
	}
	// said deja en la auditoría las tres formas de nombrar un proyecto. Sin `ago`, como se escribe hoy; con él, como una línea de
	// antes: con su fecha y sin identificador.
	said := func(slug, mark string, ago time.Duration) {
		t.Helper()
		for _, x := range []struct {
			kind, id, action string
			detail           map[string]any
		}{
			{"project", slug, mark + ".nombre", nil},
			{"approval", slug + "/t1", mark + ".detalle", map[string]any{"proyecto": slug}},
			{"change", org.Slug + "/" + slug + "@3", mark + ".cambio", nil},
		} {
			if ago == 0 {
				if err := audit.Write(ctx, e.q, audit.Event{OrgID: &org.ID, ActorID: robot.ID, ActorKind: "agent", Action: x.action,
					ResourceKind: x.kind, ResourceID: x.id, Detail: x.detail}); err != nil {
					t.Fatal(err)
				}
				continue
			}
			detail := x.detail
			if detail == nil {
				detail = map[string]any{}
			}
			exec(`INSERT INTO audit_events (at, org_id, actor_id, actor_kind, action, resource_kind, resource_id, detail)
				VALUES (now() - make_interval(secs => $1), $2, $3, 'agent', $4, $5, $6, $7)`,
				ago.Seconds(), org.ID, robot.ID, x.action, x.kind, x.id, detail)
		}
	}
	count := func(where string, args ...any) (n int) {
		t.Helper()
		if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE `+where, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	secret := project("cofre", "private")
	older(secret)
	said("cofre", "qx.viejo", 0)
	said("cofre", "qx.antiguo", 3*time.Hour)
	if n := count(`action LIKE 'qx.viejo.%' AND project_id = $1`, secret.ID); n != 3 {
		t.Fatalf("lo que se escribe hoy lleva el identificador: %d", n)
	}
	if n := count(`action LIKE 'qx.antiguo.%' AND project_id IS NULL`); n != 3 {
		t.Fatalf("las líneas de antes: %d", n)
	}
	history := project("historia", "public")
	older(history)
	said("historia", "qx.historia.antes", 2*time.Hour)

	exec(`DELETE FROM projects WHERE id = $1`, secret.ID)
	project("cofre", "public")
	said("cofre", "qx.nuevo", 0)

	ts := httptest.NewServer(e.srv.Handler())
	t.Cleanup(ts.Close)
	raw, _, err := tokens.New(e.pl, authz.New(e.q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(beto), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: beto, Name: "bitacora", Permissions: []authz.Action{authz.ProjectRead, authz.UserRead, authz.AccountSessions}})
	if err != nil {
		t.Fatal(err)
	}
	asBeto := e.loginAs(t, "beto")
	const page = "/ajustes/agentes/robot/actividad"
	const api = "/api/v1/agents/robot/activity"

	byAPI := func(path, token string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(b)
	}
	cfgDir := t.TempDir()
	byJh := func() string {
		t.Helper()
		var out, errs bytes.Buffer
		code := terminal.Ejecutar(ctx, terminal.Entorno{Args: []string{"agente", "actividad", "robot"}, Entrada: strings.NewReader(""), Salida: &out, Errores: &errs,
			Var: func(k string) string {
				switch k {
				case "JH_TOKEN":
					return raw
				case "JH_SERVIDOR":
					return ts.URL
				case "JH_CONFIG":
					return cfgDir
				}
				return ""
			},
			Maquina: "prueba", Sistema: "prueba"})
		if code != 0 {
			t.Fatalf("jh: salida %d %s %s", code, out.String(), errs.String())
		}
		return out.String()
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(raw)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	byMCP := func() string {
		t.Helper()
		res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "agent_activity", Arguments: map[string]any{"agent": "robot"}})
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, part := range res.Content {
			if tc, ok := part.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		if res.IsError {
			t.Fatal(b.String())
		}
		return b.String()
	}
	everywhere := func(when string, yes, no []string) {
		t.Helper()
		e.cookie = asBeto
		web := expect(t, e.get(t, page), http.StatusOK)
		code, list := byAPI(api, raw)
		if code != http.StatusOK {
			t.Fatalf("%s: API %d %s", when, code, list)
		}
		for name, text := range map[string]string{"web": web, "API": list, "jh": byJh(), "MCP": byMCP()} {
			for _, mark := range yes {
				for _, suffix := range []string{".nombre", ".detalle", ".cambio"} {
					if !strings.Contains(text, mark+suffix) {
						t.Errorf("%s, %s: falta %s%s", when, name, mark, suffix)
					}
				}
			}
			for _, mark := range no {
				if strings.Contains(text, mark) {
					t.Errorf("%s, %s: sale %s", when, name, mark)
				}
			}
		}
	}

	everywhere("nombre reutilizado", []string{"qx.nuevo", "qx.historia.antes"}, []string{"qx.viejo", "qx.antiguo"})
	if code, body := byAPI(api+"/summary", raw); code != http.StatusOK || !strings.Contains(body, `"total":6`) {
		t.Errorf("resumen: %d %s", code, body)
	}
	if code, body := byAPI(api+"?project="+org.Slug+"/cofre", raw); code != http.StatusOK || !strings.Contains(body, "qx.nuevo") ||
		strings.Contains(body, "qx.viejo") || strings.Contains(body, "qx.antiguo") {
		t.Errorf("por proyecto: %d %s", code, body)
	}
	// Quien no tiene sesión ni token no ve nada.
	e.cookie = nil
	if w := e.get(t, page); w.Code == http.StatusOK || strings.Contains(w.Body.String(), "qx.") {
		t.Errorf("visitante por la web: %d", w.Code)
	}
	if code, body := byAPI(api, ""); code != http.StatusUnauthorized || strings.Contains(body, "qx.") {
		t.Errorf("visitante por la API: %d %s", code, body)
	}

	// Renombrado a una dirección que dejó libre otro proyecto borrado: llega con su historia y sin la del otro.
	gone := project("relevo", "private")
	older(gone)
	said("relevo", "qx.previo", 3*time.Hour)
	exec(`DELETE FROM projects WHERE id = $1`, gone.ID)
	if _, err := e.q.RenameProjectSlug(ctx, store.RenameProjectSlugParams{NewSlug: "relevo", ID: history.ID, OrgID: org.ID}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddRenameRedirect(ctx, store.AddRenameRedirectParams{OrgID: org.ID, Slug: "historia", ProjectID: &history.ID, Actor: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddRenamedName(ctx, store.AddRenamedNameParams{Kind: "project", Slug: "historia", Subject: history.ID, RenamedBy: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	said("relevo", "qx.relevo", 0)
	everywhere("renombrado", []string{"qx.nuevo", "qx.historia.antes", "qx.relevo"}, []string{"qx.viejo", "qx.antiguo", "qx.previo"})

	// Traspasado: la historia va con él.
	other, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: other.ID, UserID: ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	exec(`SELECT jighub_traspasar_proyecto($1, $2, $3, $4)`, history.ID, org.ID, other.ID, ana.ID)
	for _, o := range []store.Organization{org, other} {
		if err := audit.Write(ctx, e.q, audit.Event{OrgID: &o.ID, ActorID: ana.ID, Action: audit.ProjectTransferred, ResourceKind: "project", ResourceID: "relevo"}); err != nil {
			t.Fatal(err)
		}
	}
	everywhere("traspasado", []string{"qx.nuevo", "qx.historia.antes", "qx.relevo"}, []string{"qx.viejo", "qx.antiguo", "qx.previo"})
	if code, body := byAPI(api+"?project=otra/relevo", raw); code != http.StatusOK || !strings.Contains(body, "qx.historia.antes") || strings.Contains(body, "qx.previo") {
		t.Errorf("traspasado, por proyecto: %d %s", code, body)
	}
}
