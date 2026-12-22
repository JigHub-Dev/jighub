package scim

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// fake es un Backend en memoria: deja ver qué le llegó y devuelve lo que la prueba prepare.
type fake struct {
	tokens map[string]string // slug de la organización → token
	user   accounts.ScimUser
	group  accounts.ScimGroup
	err    error

	listFilter accounts.ScimUserFilter
	listStart  int
	listCount  int
	groupFilt  accounts.ScimGroupFilter
	created    *accounts.ScimUserInput
	updated    *accounts.ScimUserInput
	updatedID  uuid.UUID
	gCreated   *accounts.ScimGroupInput
	gUpdated   *accounts.ScimGroupInput
	deactiv    []uuid.UUID
	gDeleted   []uuid.UUID
}

func (f *fake) ScimAuthenticate(_ context.Context, org, raw, ip string) (accounts.ScimPrincipal, error) {
	if f.tokens[org] == "" || f.tokens[org] != raw {
		return accounts.ScimPrincipal{}, accounts.ErrScimUnauthorized
	}
	return accounts.ScimPrincipal{Org: store.Organization{ID: uuid.New(), Slug: org}, TokenID: uuid.New(), TokenName: "Okta", DefaultRole: authz.RoleContributor, IP: ip}, nil
}

func (f *fake) ScimListUsers(_ context.Context, _ accounts.ScimPrincipal, fl accounts.ScimUserFilter, start, count int) ([]accounts.ScimUser, int, error) {
	f.listFilter, f.listStart, f.listCount = fl, start, count
	if f.err != nil {
		return nil, 0, f.err
	}
	return []accounts.ScimUser{f.user}, 41, nil
}
func (f *fake) ScimGetUser(context.Context, accounts.ScimPrincipal, uuid.UUID) (accounts.ScimUser, error) {
	return f.user, f.err
}
func (f *fake) ScimCreateUser(_ context.Context, _ accounts.ScimPrincipal, in accounts.ScimUserInput) (accounts.ScimUser, error) {
	f.created = &in
	return f.user, f.err
}
func (f *fake) ScimUpdateUser(_ context.Context, _ accounts.ScimPrincipal, id uuid.UUID, in accounts.ScimUserInput) (accounts.ScimUser, error) {
	f.updated, f.updatedID = &in, id
	return f.user, f.err
}
func (f *fake) ScimDeactivateUser(_ context.Context, _ accounts.ScimPrincipal, id uuid.UUID) error {
	f.deactiv = append(f.deactiv, id)
	return f.err
}
func (f *fake) ScimListGroups(_ context.Context, _ accounts.ScimPrincipal, fl accounts.ScimGroupFilter, _, _ int) ([]accounts.ScimGroup, int, error) {
	f.groupFilt = fl
	return []accounts.ScimGroup{f.group}, 1, f.err
}
func (f *fake) ScimGetGroup(context.Context, accounts.ScimPrincipal, uuid.UUID) (accounts.ScimGroup, error) {
	return f.group, f.err
}
func (f *fake) ScimCreateGroup(_ context.Context, _ accounts.ScimPrincipal, in accounts.ScimGroupInput) (accounts.ScimGroup, error) {
	f.gCreated = &in
	return f.group, f.err
}
func (f *fake) ScimUpdateGroup(_ context.Context, _ accounts.ScimPrincipal, _ uuid.UUID, in accounts.ScimGroupInput) (accounts.ScimGroup, error) {
	f.gUpdated = &in
	return f.group, f.err
}
func (f *fake) ScimDeleteGroup(_ context.Context, _ accounts.ScimPrincipal, id uuid.UUID) error {
	f.gDeleted = append(f.gDeleted, id)
	return f.err
}

const tokAcme = "jh_scim_acmeacmeacmeacmeacmeacmeacmeacmeacmeacme"

func newFake() *fake {
	id := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	gid := uuid.MustParse("22222222-2222-4222-8222-222222222222")
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	return &fake{
		tokens: map[string]string{"acme": tokAcme, "otra": "jh_scim_otraotraotraotraotraotraotraotraotraotra"},
		user: accounts.ScimUser{ID: id, Handle: "ana", DisplayName: "Ana Pérez", Email: "ana@acme.com", UserName: "ana@acme.com", ExternalID: "00u1",
			Active: true, Role: "contributor", Linked: true, Created: now, Modified: now},
		group: accounts.ScimGroup{ID: gid, Slug: "plataforma", Name: "Plataforma", Created: now, Members: []accounts.ScimMember{{ID: id, Display: "Ana Pérez"}}},
	}
}

type call struct {
	method, path, body string
	token              string
	header             map[string]string
}

func do(t *testing.T, h http.Handler, c call) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(c.method, "https://hub.example"+c.path, strings.NewReader(c.body))
	if c.token != "" {
		r.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.body != "" {
		r.Header.Set("Content-Type", "application/scim+json")
	}
	for k, v := range c.header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func decode(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("la respuesta no es JSON (%d): %s", w.Code, w.Body.String())
	}
	return m
}

func wantStatus(t *testing.T, w *httptest.ResponseRecorder, code int) map[string]any {
	t.Helper()
	if w.Code != code {
		t.Fatalf("código %d, se esperaba %d: %s", w.Code, code, w.Body.String())
	}
	if code == http.StatusNoContent || code == http.StatusNotModified {
		return nil
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/scim+json") {
		t.Errorf("Content-Type %q, se esperaba application/scim+json", ct)
	}
	return decode(t, w)
}

func wantError(t *testing.T, w *httptest.ResponseRecorder, code int, scimType string) {
	t.Helper()
	m := wantStatus(t, w, code)
	schemas, _ := m["schemas"].([]any)
	if len(schemas) != 1 || schemas[0] != SchemaError {
		t.Errorf("schemas del error: %v", m["schemas"])
	}
	if m["status"] != strconv.Itoa(code) {
		t.Errorf("status = %v, se esperaba el texto %d", m["status"], code)
	}
	if scimType != "" && m["scimType"] != scimType {
		t.Errorf("scimType = %v, se esperaba %q", m["scimType"], scimType)
	}
	if d, _ := m["detail"].(string); d == "" {
		t.Error("el error debe llevar detail")
	}
}

func TestAutenticacion(t *testing.T) {
	f := newFake()
	h := New(f, "https://hub.example")

	w := do(t, h, call{method: "GET", path: "/scim/v2/acme/Users"})
	wantError(t, w, 401, "")
	if !strings.HasPrefix(w.Header().Get("WWW-Authenticate"), "Bearer") {
		t.Errorf("falta WWW-Authenticate: %q", w.Header().Get("WWW-Authenticate"))
	}

	wantError(t, do(t, h, call{method: "GET", path: "/scim/v2/acme/Users", token: "jh_scim_mal"}), 401, "")
	// El token de otra organización no sirve aquí, y se contesta igual que un token roto.
	other := do(t, h, call{method: "GET", path: "/scim/v2/acme/Users", token: f.tokens["otra"]})
	wantError(t, other, 401, "")
	// Una organización que no existe se contesta igual: no se revela cuáles hay.
	wantError(t, do(t, h, call{method: "GET", path: "/scim/v2/no-existe/Users", token: tokAcme}), 401, "")
	for _, mala := range []string{`x%5C..%5Cacme`, "acme%3F", "acme%23", "ac%2Fme", "ac%2Fme|", "ACME"} {
		wantError(t, do(t, h, call{method: "GET", path: "/scim/v2/" + mala + "/Users", token: tokAcme}), 404, "")
	}
	// Un esquema que no es Bearer no sirve.
	wantError(t, do(t, h, call{method: "GET", path: "/scim/v2/acme/Users", header: map[string]string{"Authorization": "Basic " + tokAcme}}), 401, "")
	// El token nunca va en la dirección.
	wantError(t, do(t, h, call{method: "GET", path: "/scim/v2/acme/Users?access_token=" + tokAcme}), 400, "invalidSyntax")
	if len(f.deactiv) != 0 || f.created != nil || f.updated != nil {
		t.Error("una petición sin autenticar no debe llegar al servicio")
	}
	wantStatus(t, do(t, h, call{method: "GET", path: "/scim/v2/acme/Users", token: tokAcme}), 200)
}

func TestDescubrimiento(t *testing.T) {
	h := New(newFake(), "https://hub.example/")

	cfg := wantStatus(t, do(t, h, call{method: "GET", path: "/scim/v2/acme/ServiceProviderConfig", token: tokAcme}), 200)
	for _, k := range []string{"patch", "etag", "filter"} {
		if m, _ := cfg[k].(map[string]any); m["supported"] != true {
			t.Errorf("%s debería estar soportado: %v", k, cfg[k])
		}
	}
	for _, k := range []string{"bulk", "sort", "changePassword"} {
		if m, _ := cfg[k].(map[string]any); m["supported"] != false {
			t.Errorf("%s no está soportado: %v", k, cfg[k])
		}
	}
	if f, _ := cfg["filter"].(map[string]any); f["maxResults"] != float64(200) {
		t.Errorf("maxResults = %v", f["maxResults"])
	}
	auth, _ := cfg["authenticationSchemes"].([]any)
	if len(auth) != 1 || auth[0].(map[string]any)["type"] != "oauthbearertoken" {
		t.Errorf("authenticationSchemes: %v", cfg["authenticationSchemes"])
	}
	if loc := cfg["meta"].(map[string]any)["location"]; loc != "https://hub.example/scim/v2/acme/ServiceProviderConfig" {
		t.Errorf("location = %v (la barra final de la URL base no debe duplicarse)", loc)
	}

	rt := wantStatus(t, do(t, h, call{method: "GET", path: "/scim/v2/acme/ResourceTypes", token: tokAcme}), 200)
	if rt["totalResults"] != float64(2) {
		t.Errorf("ResourceTypes: %v", rt["totalResults"])
	}
	one := wantStatus(t, do(t, h, call{method: "GET", path: "/scim/v2/acme/ResourceTypes/User", token: tokAcme}), 200)
	if one["endpoint"] != "/Users" || one["schema"] != SchemaUser {
		t.Errorf("ResourceType User: %v", one)
	}
	sc := wantStatus(t, do(t, h, call{method: "GET", path: "/scim/v2/acme/Schemas", token: tokAcme}), 200)
	if sc["totalResults"] != float64(2) {
		t.Errorf("Schemas: %v", sc["totalResults"])
	}
	user := wantStatus(t, do(t, h, call{method: "GET", path: "/scim/v2/acme/Schemas/" + SchemaUser, token: tokAcme}), 200)
	if user["id"] != SchemaUser || len(user["attributes"].([]any)) < 5 {
		t.Errorf("esquema User: %v", user)
	}
	wantError(t, do(t, h, call{method: "GET", path: "/scim/v2/acme/Schemas/urn:otro", token: tokAcme}), 404, "")
	wantError(t, do(t, h, call{method: "POST", path: "/scim/v2/acme/Schemas", token: tokAcme}), 405, "")
}

func TestListaDeUsuarios(t *testing.T) {
	f := newFake()
	h := New(f, "https://hub.example")

	w := do(t, h, call{method: "GET", token: tokAcme, path: `/scim/v2/acme/Users?filter=userName%20eq%20%22Ana%40Acme.com%22&startIndex=3&count=10`})
	m := wantStatus(t, w, 200)
	if f.listFilter.UserName != "Ana@Acme.com" || f.listStart != 3 || f.listCount != 10 {
		t.Errorf("filtro y página que llegaron: %+v %d %d", f.listFilter, f.listStart, f.listCount)
	}
	if sch := m["schemas"].([]any); sch[0] != SchemaList {
		t.Errorf("schemas: %v", sch)
	}
	if m["totalResults"] != float64(41) || m["startIndex"] != float64(3) || m["itemsPerPage"] != float64(1) {
		t.Errorf("paginación: %v %v %v", m["totalResults"], m["startIndex"], m["itemsPerPage"])
	}
	res := m["Resources"].([]any)
	u := res[0].(map[string]any)
	if u["userName"] != "ana@acme.com" || u["active"] != true || u["externalId"] != "00u1" || u["displayName"] != "Ana Pérez" {
		t.Errorf("usuario: %v", u)
	}
	if e := u["emails"].([]any)[0].(map[string]any); e["value"] != "ana@acme.com" || e["primary"] != true {
		t.Errorf("emails: %v", u["emails"])
	}
	if r := u["roles"].([]any)[0].(map[string]any); r["value"] != "contributor" {
		t.Errorf("roles: %v", u["roles"])
	}
	meta := u["meta"].(map[string]any)
	if meta["resourceType"] != "User" || meta["location"] != "https://hub.example/scim/v2/acme/Users/11111111-1111-4111-8111-111111111111" || !strings.HasPrefix(meta["version"].(string), `W/"`) {
		t.Errorf("meta: %v", meta)
	}
	for _, k := range []string{"password", "token", "secret"} {
		if _, ok := u[k]; ok {
			t.Errorf("la respuesta no debe llevar %q", k)
		}
	}

	// Valores por defecto y topes: 100 por página, máximo 200, 0 deja solo el total, basura se toma como si faltara.
	for q, want := range map[string][2]int{"": {1, 100}, "?count=1000": {1, 200}, "?count=0": {1, 0}, "?count=-5": {1, 0}, "?startIndex=0": {1, 100},
		"?startIndex=abc&count=xyz": {1, 100}, "?startIndex=-3": {1, 100}} {
		do(t, h, call{method: "GET", token: tokAcme, path: "/scim/v2/acme/Users" + q})
		if f.listStart != want[0] || f.listCount != want[1] {
			t.Errorf("%q: start=%d count=%d, se esperaba %v", q, f.listStart, f.listCount, want)
		}
	}

	// externalId y varios atributos con and.
	do(t, h, call{method: "GET", token: tokAcme, path: `/scim/v2/acme/Users?filter=externalId+eq+%2200u1%22+and+userName+eq+%22a%22`})
	if f.listFilter.ExternalID != "00u1" || f.listFilter.UserName != "a" {
		t.Errorf("filtro con and: %+v", f.listFilter)
	}

	// Un filtro que no se entiende es un error: no se devuelve todo.
	wantError(t, do(t, h, call{method: "GET", token: tokAcme, path: `/scim/v2/acme/Users?filter=userName+co+%22a%22`}), 400, "invalidFilter")
	wantError(t, do(t, h, call{method: "GET", token: tokAcme, path: `/scim/v2/acme/Users?filter=active+eq+true`}), 400, "invalidFilter")
}

func TestAltaDeUsuario(t *testing.T) {
	f := newFake()
	h := New(f, "https://hub.example")
	body := `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"Ana@Acme.com","externalId":"00u1","name":{"givenName":"Ana","familyName":"Pérez"},"emails":[{"value":"ana@acme.com","type":"work","primary":true}],"active":true}`
	w := do(t, h, call{method: "POST", path: "/scim/v2/acme/Users", token: tokAcme, body: body})
	m := wantStatus(t, w, 201)
	if f.created == nil || *f.created.UserName != "Ana@Acme.com" || *f.created.DisplayName != "Ana Pérez" || *f.created.Email != "ana@acme.com" || !*f.created.Active {
		t.Errorf("lo que llegó al servicio: %+v", f.created)
	}
	if w.Header().Get("Location") != "https://hub.example/scim/v2/acme/Users/"+m["id"].(string) {
		t.Errorf("Location = %q", w.Header().Get("Location"))
	}
	if w.Header().Get("ETag") == "" || w.Header().Get("ETag") != m["meta"].(map[string]any)["version"] {
		t.Errorf("ETag %q debe coincidir con meta.version", w.Header().Get("ETag"))
	}

	// Errores del servicio → códigos y scimType del RFC.
	f.err = &accounts.Error{Kind: accounts.KindConflict, Msg: "Ya existe un usuario con userName «ana@acme.com»."}
	wantError(t, do(t, h, call{method: "POST", path: "/scim/v2/acme/Users", token: tokAcme, body: body}), 409, "uniqueness")
	f.err = &accounts.Error{Kind: accounts.KindInvalid, Msg: "userName es obligatorio."}
	wantError(t, do(t, h, call{method: "POST", path: "/scim/v2/acme/Users", token: tokAcme, body: `{}`}), 400, "invalidValue")
	f.err = &accounts.Error{Kind: accounts.KindForbidden, Msg: "SCIM no puede desactivar a un dueño."}
	wantError(t, do(t, h, call{method: "POST", path: "/scim/v2/acme/Users", token: tokAcme, body: body}), 403, "")
	f.err = &accounts.Error{Kind: accounts.KindQuota, Msg: "El plan permite 5 miembros."}
	wantError(t, do(t, h, call{method: "POST", path: "/scim/v2/acme/Users", token: tokAcme, body: body}), 403, "")
	f.err = context.DeadlineExceeded
	wantError(t, do(t, h, call{method: "POST", path: "/scim/v2/acme/Users", token: tokAcme, body: body}), 500, "")
	f.err = nil
	wantError(t, do(t, h, call{method: "POST", path: "/scim/v2/acme/Users", token: tokAcme, body: `no es json`}), 400, "invalidSyntax")
}

func TestUsuarioPorIdPutPatchDelete(t *testing.T) {
	f := newFake()
	h := New(f, "https://hub.example")
	path := "/scim/v2/acme/Users/" + f.user.ID.String()

	m := wantStatus(t, do(t, h, call{method: "GET", path: path, token: tokAcme}), 200)
	etag := m["meta"].(map[string]any)["version"].(string)

	// ETag: If-None-Match con la versión actual no devuelve cuerpo.
	w := do(t, h, call{method: "GET", path: path, token: tokAcme, header: map[string]string{"If-None-Match": etag}})
	wantStatus(t, w, 304)
	if w.Body.Len() != 0 {
		t.Error("un 304 no lleva cuerpo")
	}

	// PATCH estilo Okta: desactivar.
	wantStatus(t, do(t, h, call{method: "PATCH", path: path, token: tokAcme, body: `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","value":{"active":false}}]}`}), 200)
	if f.updated == nil || f.updated.Active == nil || *f.updated.Active || f.updatedID != f.user.ID {
		t.Fatalf("PATCH: %+v", f.updated)
	}
	// PATCH estilo Entra.
	f.updated = nil
	wantStatus(t, do(t, h, call{method: "PATCH", path: path, token: tokAcme, body: `{"Operations":[{"op":"Replace","path":"active","value":"True"},{"op":"Replace","path":"displayName","value":"Ana P."}]}`}), 200)
	if !*f.updated.Active || *f.updated.DisplayName != "Ana P." {
		t.Errorf("PATCH Entra: %+v", f.updated)
	}
	// PATCH mal formado.
	f.updated = nil
	wantError(t, do(t, h, call{method: "PATCH", path: path, token: tokAcme, body: `{"Operations":[{"op":"move","path":"x"}]}`}), 400, "invalidSyntax")
	if f.updated != nil {
		t.Error("un PATCH mal formado no debe llegar al servicio")
	}

	// PUT con If-Match: una versión vieja no escribe nada (412).
	put := `{"userName":"ana@acme.com","displayName":"Ana Pérez","active":true}`
	f.updated = nil
	wantError(t, do(t, h, call{method: "PUT", path: path, token: tokAcme, body: put, header: map[string]string{"If-Match": `W/"viejo"`}}), 412, "")
	if f.updated != nil {
		t.Error("If-Match que no coincide: no se escribe")
	}
	wantStatus(t, do(t, h, call{method: "PUT", path: path, token: tokAcme, body: put, header: map[string]string{"If-Match": etag}}), 200)
	if f.updated == nil {
		t.Error("If-Match que coincide: se escribe")
	}
	f.updated = nil
	wantStatus(t, do(t, h, call{method: "PUT", path: path, token: tokAcme, body: put, header: map[string]string{"If-Match": "*"}}), 200)
	if f.updated == nil {
		t.Error("If-Match * siempre deja escribir")
	}

	// DELETE desactiva, no borra, y no devuelve cuerpo.
	w = do(t, h, call{method: "DELETE", path: path, token: tokAcme})
	wantStatus(t, w, 204)
	if len(f.deactiv) != 1 || f.deactiv[0] != f.user.ID {
		t.Errorf("DELETE debe desactivar: %v", f.deactiv)
	}

	// Un id que no es uuid, o que no existe, es un 404 con formato SCIM.
	wantError(t, do(t, h, call{method: "GET", path: "/scim/v2/acme/Users/no-es-uuid", token: tokAcme}), 404, "")
	f.err = &accounts.Error{Kind: accounts.KindNotFound, Msg: "Ese usuario no existe en esta organización."}
	wantError(t, do(t, h, call{method: "GET", path: path, token: tokAcme}), 404, "")
	wantError(t, do(t, h, call{method: "DELETE", path: path, token: tokAcme}), 404, "")
	f.err = nil
	w = do(t, h, call{method: "POST", path: path, token: tokAcme})
	wantError(t, w, 405, "")
	if !strings.Contains(w.Header().Get("Allow"), "PATCH") {
		t.Errorf("Allow = %q", w.Header().Get("Allow"))
	}
}

func TestGrupos(t *testing.T) {
	f := newFake()
	h := New(f, "https://hub.example")
	gpath := "/scim/v2/acme/Groups/" + f.group.ID.String()
	uid := f.user.ID.String()

	m := wantStatus(t, do(t, h, call{method: "GET", token: tokAcme, path: `/scim/v2/acme/Groups?filter=displayName+eq+%22Plataforma%22`}), 200)
	if f.groupFilt.DisplayName != "Plataforma" {
		t.Errorf("filtro de grupos: %+v", f.groupFilt)
	}
	g := m["Resources"].([]any)[0].(map[string]any)
	if g["displayName"] != "Plataforma" || len(g["members"].([]any)) != 1 {
		t.Errorf("grupo: %v", g)
	}
	if mem := g["members"].([]any)[0].(map[string]any); mem["value"] != uid || mem["display"] != "Ana Pérez" {
		t.Errorf("miembro: %v", mem)
	}
	// excludedAttributes=members es lo que mandan Okta y Entra al listar.
	m = wantStatus(t, do(t, h, call{method: "GET", token: tokAcme, path: `/scim/v2/acme/Groups?excludedAttributes=members`}), 200)
	if _, ok := m["Resources"].([]any)[0].(map[string]any)["members"]; ok {
		t.Error("excludedAttributes=members debe quitar los miembros")
	}

	w := do(t, h, call{method: "POST", path: "/scim/v2/acme/Groups", token: tokAcme, body: `{"displayName":"Plataforma","externalId":"g1","members":[{"value":"` + uid + `"}]}`})
	wantStatus(t, w, 201)
	if f.gCreated == nil || *f.gCreated.DisplayName != "Plataforma" || f.gCreated.SetMembers == nil || len(*f.gCreated.SetMembers) != 1 {
		t.Errorf("alta de grupo: %+v", f.gCreated)
	}
	if !strings.HasSuffix(w.Header().Get("Location"), "/Groups/"+f.group.ID.String()) {
		t.Errorf("Location = %q", w.Header().Get("Location"))
	}

	wantStatus(t, do(t, h, call{method: "PATCH", path: gpath, token: tokAcme, body: `{"Operations":[{"op":"Remove","path":"members[value eq \"` + uid + `\"]"},{"op":"Replace","path":"displayName","value":"Plataforma 2"}]}`}), 200)
	if f.gUpdated == nil || len(f.gUpdated.Remove) != 1 || f.gUpdated.Remove[0] != f.user.ID || *f.gUpdated.DisplayName != "Plataforma 2" {
		t.Errorf("PATCH de grupo: %+v", f.gUpdated)
	}
	wantStatus(t, do(t, h, call{method: "PUT", path: gpath, token: tokAcme, body: `{"displayName":"X","members":[]}`}), 200)
	if f.gUpdated.SetMembers == nil || len(*f.gUpdated.SetMembers) != 0 {
		t.Errorf("PUT con members vacío vacía el grupo: %+v", f.gUpdated)
	}
	wantStatus(t, do(t, h, call{method: "DELETE", path: gpath, token: tokAcme}), 204)
	if len(f.gDeleted) != 1 {
		t.Errorf("DELETE de grupo: %v", f.gDeleted)
	}
	f.err = &accounts.Error{Kind: accounts.KindConflict, Msg: "Ya hay un grupo llamado «Plataforma»."}
	wantError(t, do(t, h, call{method: "POST", path: "/scim/v2/acme/Groups", token: tokAcme, body: `{"displayName":"Plataforma"}`}), 409, "uniqueness")
}

func TestRutasQueNoExisten(t *testing.T) {
	h := New(newFake(), "https://hub.example")
	for _, p := range []string{"/scim/v2/acme", "/scim/v2/acme/Otra", "/scim/v2/acme/Users/a/b", "/scim/v2/acme/ServiceProviderConfig/x"} {
		wantError(t, do(t, h, call{method: "GET", path: p, token: tokAcme}), 404, "")
	}
	// El nombre del recurso no distingue mayúsculas (algunos conectores escriben /users).
	wantStatus(t, do(t, h, call{method: "GET", path: "/scim/v2/acme/users", token: tokAcme}), 200)
}

func TestEtagCambiaConLosDatos(t *testing.T) {
	f := newFake()
	a := userETag(f.user)
	f.user.Active = false
	if b := userETag(f.user); a == b {
		t.Error("el ETag del usuario debe cambiar al desactivarlo")
	}
	g1 := groupETag(f.group)
	f.group.Members = nil
	if g2 := groupETag(f.group); g1 == g2 {
		t.Error("el ETag del grupo debe cambiar al quitar miembros")
	}
	// Mismo contenido, mismo ETag (no depende del orden de los miembros).
	x, y := uuid.New(), uuid.New()
	g := accounts.ScimGroup{ID: uuid.New(), Name: "A", Members: []accounts.ScimMember{{ID: x}, {ID: y}}}
	h := g
	h.Members = []accounts.ScimMember{{ID: y}, {ID: x}}
	if groupETag(g) != groupETag(h) {
		t.Error("el orden de los miembros no debe cambiar el ETag")
	}
}

var _ = pgtype.Timestamptz{}
