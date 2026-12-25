package api_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

type cuerpoTardio struct {
	io.Reader
	antes func()
}

func (c *cuerpoTardio) Read(p []byte) (int, error) {
	if c.antes != nil {
		c.antes()
		c.antes = nil
	}
	return c.Reader.Read(p)
}

// Quien queda suspendida mientras su propuesta llega ya no la crea.
func TestSuspendidaMientrasLlegaLaPropuesta(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	tok := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose)
	in := `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"# Guía\n"}]}`
	req := httptest.NewRequest("POST", "/api/v1/projects/acme/abierto/proposals", &cuerpoTardio{strings.NewReader(in), func() {
		if err := f.q.SetUserDisabled(context.Background(), store.SetUserDisabledParams{ID: f.beto.ID, DisabledAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Error(err)
		}
	}})
	req.RemoteAddr = "198.51.100.3:5555"
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "invalid_token") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

// enviaTarde manda la petición y hace `antes` cuando el permiso ya se miró y el cuerpo todavía está llegando.
func (f *fixture) enviaTarde(path, token, body string, antes func()) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, &cuerpoTardio{strings.NewReader(body), antes})
	req.RemoteAddr = "198.51.100.3:5555"
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	return w
}

func conPropuestas(t *testing.T, jd ...*jigd.Client) *fixture {
	t.Helper()
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	tools := api.Tools{Conv: cs}
	if len(jd) > 0 {
		tools.JD = jd[0]
	}
	f.a.SetTools(tools)
	f.a.SetProposals(api.ProposalTools{Props: svc})
	return f
}

// El proyecto se vuelve a leer con el cuerpo ya recibido: si se archivó entretanto, no entra nada.
func TestArchivadoMientrasLlegaLaPropuesta(t *testing.T) {
	f := conPropuestas(t)
	tok := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose)
	w := f.enviaTarde("/api/v1/projects/acme/abierto/proposals", tok, `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"# Guía\n"}]}`, func() {
		if _, err := f.pool.Exec(context.Background(), "UPDATE projects SET archived_at = now() WHERE id = $1", f.pub.ID); err != nil {
			t.Error(err)
		}
	})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "project_archived") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

// Quien actualizaba la propuesta de otra porque podía unir, y deja de poder mientras llega el cuerpo, ya no la actualiza.
func TestSinPoderUnirMientrasLlegaLaVersionDeOtra(t *testing.T) {
	f := conPropuestas(t)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose)
	base := "/api/v1/projects/acme/abierto/proposals"
	if w := f.enviaTarde(base, ana, `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"# Guía\n"}]}`, nil); w.Code != http.StatusCreated {
		t.Fatalf("crear: %d %s", w.Code, w.Body.String())
	}
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand)
	w := f.enviaTarde(base+"/1/versions", beto, `{"version":1,"files":[{"path":"docs/guia.md","content":"# Otra\n"}]}`, func() {
		if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.beto.ID, Role: "reader"}); err != nil {
			t.Error(err)
		}
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

// Quien deja de poder unir mientras llega el cuerpo ya no crea versiones, marcadores ni troncos.
func TestSinPoderUnirMientrasLlegaElCuerpo(t *testing.T) {
	for path, body := range map[string]string{
		"releases": `{"tag":"v1"}`,
		"markers":  `{"name":"listo","kind":"fixed","tx":1,"reason":"prueba"}`,
		"trunks":   `{"name":"otro","purpose":"probar"}`,
	} {
		t.Run(path, func(t *testing.T) {
			f := setup(t)
			f.withReleases(t)
			tok := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand)
			w := f.enviaTarde("/api/v1/projects/acme/abierto/"+path, tok, body, func() {
				if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.beto.ID, Role: "reader"}); err != nil {
					t.Error(err)
				}
			})
			if w.Code != http.StatusForbidden {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
		})
	}
}

// Quien queda bloqueada en el proyecto mientras su propuesta llega ya no la crea.
func TestBloqueadaMientrasLlegaLaPropuesta(t *testing.T) {
	f := conPropuestas(t)
	f.withCommunity()
	tok := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose)
	w := f.enviaTarde("/api/v1/projects/acme/abierto/proposals", tok, `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"# Guía\n"}]}`, func() {
		if err := f.q.SanctionBlock(context.Background(), store.SanctionBlockParams{ProjectID: f.pub.ID, UserID: f.beto.ID, Reason: "spam", CreatedBy: &f.ana.ID}); err != nil {
			t.Error(err)
		}
	})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), community.CodeBlockedInProject) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

// Publicar y borrar tampoco lo hace quien está bloqueada en el proyecto.
func TestBloqueadaNoPublicaNiBorra(t *testing.T) {
	f := setup(t)
	f.withReleases(t)
	f.withCommunity()
	tok := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand)
	if err := f.q.SanctionBlock(context.Background(), store.SanctionBlockParams{ProjectID: f.pub.ID, UserID: f.beto.ID, Reason: "spam", CreatedBy: &f.ana.ID}); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"POST", "releases/v1/publish"}, {"DELETE", "releases/v1"}, {"DELETE", "markers/listo"}} {
		if code, o, _ := f.send(c[0], "/api/v1/projects/acme/abierto/"+c[1], tok, ""); code != http.StatusForbidden || errCode(o) != community.CodeBlockedInProject {
			t.Errorf("%s %s: %d %v", c[0], c[1], code, o)
		}
	}
}

// Por MCP también: un token revocado mientras llega el cuerpo ya no escribe.
func TestTokenRevocadoMientrasLlegaPorMCP(t *testing.T) {
	f := conPropuestas(t)
	ctx := context.Background()
	const ip = "198.51.100.3"
	tok := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose)
	pr, err := f.tok.AuthenticateMCP(ctx, tok, ip)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/v1/projects/acme/abierto/proposals", &cuerpoTardio{strings.NewReader(`{"title":"Una guía","files":[{"path":"docs/guia.md","content":"# Guía\n"}]}`), func() {
		if err := f.tok.Revoke(ctx, f.caller(f.beto), pr.Token.ID); err != nil {
			t.Error(err)
		}
	}})
	req = req.WithContext(api.Internal(req.Context(), pr, ip))
	req.RemoteAddr = ip + ":0"
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "invalid_token") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
