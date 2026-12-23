package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/api"
	"jighub/internal/config"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// orgsFake solo sabe buscar organizaciones por slug y por identificador SSO, que es lo único que pide la capa de contexto.
type orgsFake struct {
	store.Querier
	ids map[string]uuid.UUID
}

func (f orgsFake) GetOrgBySlug(_ context.Context, slug string) (store.Organization, error) {
	id, ok := f.ids[slug]
	if !ok {
		return store.Organization{}, pgx.ErrNoRows
	}
	return store.Organization{ID: id, Slug: slug}, nil
}

func (f orgsFake) GetOrgBySSORef(_ context.Context, ref string) (store.Organization, error) {
	for slug, id := range f.ids {
		if ref == "ref-"+slug {
			return store.Organization{ID: id, Slug: slug}, nil
		}
	}
	return store.Organization{}, pgx.ErrNoRows
}

// «acme-antes» es el nombre que tenía acme.
func (f orgsFake) GetOrgByFormerSlug(_ context.Context, slug string) (store.Organization, error) {
	if slug != "acme-antes" {
		return store.Organization{}, pgx.ErrNoRows
	}
	return store.Organization{ID: f.ids["acme"], Slug: "acme"}, nil
}

func rlsServer() (*Server, uuid.UUID, uuid.UUID) {
	acme, otra := uuid.New(), uuid.New()
	return &Server{
		cfg: config.Config{Mode: config.ModeCloud},
		q:   orgsFake{ids: map[string]uuid.UUID{"acme": acme, "otra": otra}},
		api: api.New(api.Deps{}),
	}, acme, otra
}

func TestRlsContextoPorRuta(t *testing.T) {
	s, acme, otra := rlsServer()
	cases := []struct {
		method, path string
		Org          uuid.UUID `json:"-"`
		maint, None  bool
	}{
		{"GET", "/acme/jighub/arbol/src", acme, false, false},
		{"POST", "/otra/jighub/cambio/3/comentarios", otra, false, false},
		{"GET", "/acme/tableros", acme, false, false},
		{"GET", "/orgs/acme/miembros", acme, false, false},
		{"GET", "/orgs/otra/auditoria", otra, false, false},
		{"GET", "/orgs", uuid.Nil, true, false},
		{"GET", "/scim/v2/acme/Users", acme, false, false},
		{"POST", "/scim/v2/otra/Groups", otra, false, false},
		{"GET", "/scim/v2/acme-antes/Users", acme, false, false},
		{"GET", "/scim/v2/inexistente/Users", uuid.Nil, false, true},
		{"GET", "/", uuid.Nil, true, false},
		{"GET", "/colecciones", uuid.Nil, true, false},
		{"GET", "/u/ana", uuid.Nil, true, false},
		{"GET", "/admin/auditoria", uuid.Nil, true, false},
		{"GET", "/ajustes/tokens", uuid.Nil, true, false},
		{"POST", "/invitacion/abc/aceptar", uuid.Nil, true, false},
		{"POST", "/oauth/token", uuid.Nil, true, false},
		{"GET", "/bienvenida", uuid.Nil, true, false},
		{"GET", "/migrar/github", uuid.Nil, true, false},
		{"POST", "/migraciones/abc/cancelar", uuid.Nil, true, false},
		{"GET", "/ayuda/cuentas", uuid.Nil, false, true},
		{"GET", "/insignias", uuid.Nil, false, true},
		{"GET", "/avatar/0123456789abcdef0123456789abcdef", uuid.Nil, false, true},
		{"GET", "/avatar/0123456789abcdef0123456789abcdef/p", uuid.Nil, false, true},
		{"POST", "/v1/land", uuid.Nil, false, true},
		{"GET", "/sso/ref-acme/entrar", acme, false, false},
		{"GET", "/sso/ref-otra/callback?code=x&state=y", otra, false, false},
		{"GET", "/sso/ref-acme/saml/metadata", acme, false, false},
		{"GET", "/sso/ref-acme/saml/entrar?prueba=1", acme, false, false},
		{"POST", "/sso/ref-otra/saml/acs", otra, false, false},
		{"GET", "/sso/entrar", uuid.Nil, true, false},
		{"POST", "/sso/entrar", uuid.Nil, true, false},
		{"GET", "/sso/inexistente/entrar", uuid.Nil, false, true},
		{"GET", "/sso/acme/entrar", uuid.Nil, false, true}, // el nombre corto no abre nada
		{"GET", "/sso", uuid.Nil, false, true},
		{"PATCH", "/scim/v2/otra/Groups/abc", otra, false, false},
		{"GET", "/scim/v2/ACME/ServiceProviderConfig", acme, false, false},
		{"GET", "/scim/v2", uuid.Nil, false, true},
		{"GET", "/scim/v1/acme/Users", uuid.Nil, false, true},
		{"GET", "/static/app.css", uuid.Nil, false, true},
		{"GET", "/salud", uuid.Nil, false, true},
		{"GET", "/.well-known/jwks.json", uuid.Nil, false, true},
		{"GET", "/no-existe/proyecto", uuid.Nil, false, true},
		{"GET", "/api/v1/orgs/acme/members", acme, false, false},
		{"GET", "/api/v1/projects/otra/abierto", otra, false, false},
		{"GET", "/api/v1/projects/otra/abierto/issues", otra, false, false},
		{"GET", "/api/v1/user", uuid.Nil, true, false},
		{"GET", "/api/v1/projects", uuid.Nil, true, false},
		{"GET", "/api/v1/orgs", uuid.Nil, true, false},
		{"GET", "/api/v1/ruta-sin-clasificar", uuid.Nil, false, true},
		{"GET", "/api/v1/projects/inexistente/p", uuid.Nil, false, true},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, c.path, nil)
		sc := rls.From(s.scopeOf(r))
		if sc.Org != c.Org || sc.Maintenance != c.maint || sc.None() != c.None {
			t.Errorf("%s %s: %+v; quiero org=%v mantenimiento=%v nada=%v", c.method, c.path, sc, c.Org, c.maint, c.None)
		}
		if sc.Maintenance && sc.Why == "" {
			t.Errorf("%s %s: mantenimiento sin razón", c.method, c.path)
		}
	}
}

// Lo que la petición traiga en su contexto no cuenta: la capa parte siempre de vacío.
func TestRlsNoHeredaContexto(t *testing.T) {
	s, _, _ := rlsServer()
	r := httptest.NewRequest("GET", "/static/app.css", nil)
	r = r.WithContext(rls.Maintenance(r.Context(), "colado desde fuera"))
	if sc := rls.From(s.scopeOf(r)); !sc.None() {
		t.Errorf("una ruta sin datos de organización heredó el contexto de la petición: %+v", sc)
	}
}

// Toda ruta reservada tiene que estar clasificada: una nueva sin clasificar no vería nada en modo cloud.
func TestRlsRutasReservadas(t *testing.T) {
	var sin []string
	for seg := range reserved {
		if seg == "api" { // la API se clasifica por patrón de ruta (api.Scope)
			continue
		}
		if _, ok := rlsMaint[seg]; !ok && !rlsNone[seg] && rlsPinned[seg] == "" {
			sin = append(sin, seg)
		}
	}
	sort.Strings(sin)
	if len(sin) > 0 {
		t.Errorf("rutas reservadas sin clasificar para la RLS (añádelas a rlsMaint con su porqué, a rlsNone o a rlsPinned): %v", sin)
	}
	for seg := range rlsMaint {
		if !reserved[seg] {
			t.Errorf("rlsMaint tiene %q, que no es un segmento reservado", seg)
		}
	}
	for seg := range rlsPinned {
		if !reserved[seg] {
			t.Errorf("rlsPinned tiene %q, que no es un segmento reservado", seg)
		}
		if _, dup := rlsMaint[seg]; dup || rlsNone[seg] {
			t.Errorf("%q está en rlsPinned y también en rlsMaint o rlsNone", seg)
		}
	}
	for seg := range rlsNone {
		if !reserved[seg] {
			t.Errorf("rlsNone tiene %q, que no es un segmento reservado", seg)
		}
		if _, dup := rlsMaint[seg]; dup {
			t.Errorf("%q está en rlsMaint y en rlsNone", seg)
		}
	}
}

func TestRlsSingleNoCambiaNada(t *testing.T) {
	s, _, _ := rlsServer()
	s.cfg.Mode = config.ModeSingle
	called := false
	h := s.scope(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if sc := rls.From(r.Context()); !sc.None() {
			t.Errorf("en single no se toca el contexto: %+v", sc)
		}
	}))
	r := httptest.NewRequest("GET", "/acme/jighub/", nil)
	h.ServeHTTP(httptest.NewRecorder(), r)
	if !called {
		t.Fatal("el manejador no corrió")
	}
}
