package oauthsrv

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/secret"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// AuthRequest son los parámetros de GET /oauth/authorize (RFC 6749 §4.1.1, RFC 7636, RFC 8707).
type AuthRequest struct {
	ResponseType        string
	ClientID            string
	RedirectURI         string
	Scope               string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
	Resources           []string
}

// Authorization es una petición de autorización ya validada contra la aplicación registrada.
type Authorization struct {
	App         store.OauthApp
	RedirectURI string
	Scopes      []string
	State       string
	Challenge   string
	Resource    string // RFC 8707; vacío: la API
}

// AuthFailure es una petición de autorización que no se puede atender. Si el cliente o la dirección de retorno no son de fiar
// (ToPage), se le dice a la persona en una página y nunca se redirige; si no, se devuelve el error a la aplicación (RFC 6749 §4.1.2.1).
type AuthFailure struct {
	ToPage      bool
	Code, Desc  string
	RedirectURI string
	State       string
	say         func(context.Context) string
}

func (f *AuthFailure) Error() string { return f.Code + ": " + f.Desc }

// Message es Desc en el idioma de ctx, para la página que lee la persona. A la aplicación va Desc.
func (f *AuthFailure) Message(ctx context.Context) string {
	if f.say == nil {
		return f.Desc
	}
	return f.say(ctx)
}

var (
	verifierRe  = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
	challengeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`) // base64url sin relleno de un SHA-256
)

// ParseAuthRequest valida la petición. Primero lo que decide si se puede redirigir (cliente y dirección de retorno); después, el resto.
func (s *Service) ParseAuthRequest(ctx context.Context, req AuthRequest) (*Authorization, *AuthFailure) {
	page := func(code string, text idioma.Texto) (*Authorization, *AuthFailure) {
		return nil, &AuthFailure{ToPage: true, Code: code, Desc: text.En(idioma.ES), say: text.T}
	}
	if req.ClientID == "" || len(req.ClientID) > 100 {
		return page("invalid_request", textos.CuentasOauthFaltaClientID)
	}
	app, err := s.q.GetOAuthAppByClientID(ctx, req.ClientID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return page("invalid_client", textos.CuentasOauthNoExisteOBorrada)
		}
		return page("server_error", textos.CuentasOauthNoSeLeyoLaApp)
	}
	redirect := req.RedirectURI
	if redirect == "" && len(app.RedirectUris) == 1 {
		redirect = app.RedirectUris[0]
	}
	if redirect == "" || !redirectMatches(app.RedirectUris, redirect) {
		return page("invalid_request", textos.CuentasOauthRetornoNoRegistrado)
	}
	fail := func(code string, text idioma.Texto) (*Authorization, *AuthFailure) {
		return nil, &AuthFailure{Code: code, Desc: text.En(idioma.ES), say: text.T, RedirectURI: redirect, State: req.State}
	}
	if req.ResponseType != "code" {
		return fail("unsupported_response_type", textos.CuentasOauthSoloCode)
	}
	if req.State == "" || len(req.State) > 512 {
		return fail("invalid_request", textos.CuentasOauthFaltaState)
	}
	if !challengeRe.MatchString(req.CodeChallenge) {
		return fail("invalid_request", textos.CuentasOauthFaltaChallenge)
	}
	if req.CodeChallengeMethod != "S256" {
		return fail("invalid_request", textos.CuentasOauthSoloS256)
	}
	scopes, ok := ParseScopes(req.Scope)
	if !ok {
		return fail("invalid_scope", textos.CuentasOauthPermisoInexistente)
	}
	if len(scopes) == 0 {
		scopes = intersect(actionStrings(defaultScopes), app.Scopes)
		if len(scopes) == 0 {
			return fail("invalid_scope", textos.CuentasOauthIndicaScope)
		}
	}
	if !subset(scopes, app.Scopes) {
		return fail("invalid_scope", textos.CuentasOauthPermisosNoRegistrados)
	}
	resource, e := s.checkResource(req.Resources)
	if e != nil {
		return nil, &AuthFailure{Code: "invalid_target", Desc: e.Desc, RedirectURI: redirect, State: req.State, say: func(ctx context.Context) string {
			return textos.CuentasOauthRecurso.T(ctx, s.APIResource(), s.MCPResource())
		}}
	}
	return &Authorization{App: app, RedirectURI: redirect, Scopes: scopes, State: req.State, Challenge: req.CodeChallenge, Resource: resource}, nil
}

// checkResource aplica RFC 8707. Los recursos son la API (vacío es la API) y el servidor MCP; un token sirve para uno solo.
func (s *Service) checkResource(rs []string) (string, *Error) {
	resource := ""
	for _, r := range rs {
		r = s.sameResource(strings.TrimRight(r, "/"))
		if r == "" {
			continue
		}
		if (r != s.APIResource() && r != s.MCPResource()) || (resource != "" && r != resource) {
			return "", oerr(400, "invalid_target", textos.CuentasOauthRecurso.T(oauthSpanish, s.APIResource(), s.MCPResource()))
		}
		resource = r
	}
	return resource, nil
}

// sameResource deja /mcp?toolsets=…&readonly=1 en /mcp: es el mismo recurso, y lo de la consulta solo elige qué herramientas
// se anuncian (internal/mcpsrv). Con cualquier otro parámetro queda como llegó y se rechaza.
func (s *Service) sameResource(r string) string {
	base, query, found := strings.Cut(r, "?")
	if !found || strings.TrimRight(base, "/") != s.MCPResource() {
		return r
	}
	q, err := url.ParseQuery(query)
	if err != nil {
		return r
	}
	for k := range q {
		if k != "toolsets" && k != "readonly" {
			return r
		}
	}
	return s.MCPResource()
}

// FailureURL es la dirección a la que se devuelve a la persona con el error, para que la aplicación lo lea. Lleva iss (RFC 9207).
func (s *Service) FailureURL(f *AuthFailure) string {
	return addParams(f.RedirectURI, map[string]string{"error": f.Code, "error_description": f.Desc, "state": f.State, "iss": s.Issuer})
}

func addParams(base string, kv map[string]string) string {
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	q := u.Query()
	for k, v := range kv {
		if v != "" {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// Selection es lo que la persona dejó al aprobar: a qué organizaciones y proyectos limita el acceso.
type Selection struct {
	All        bool // todo a lo que ya tiene acceso
	OrgIDs     []uuid.UUID
	ProjectIDs []uuid.UUID
	Extra      []string // permisos que marcó además de los pedidos (mcp_opcionales.go)
}

// OrgChoice es una organización que la persona puede elegir en la pantalla de consentimiento.
type OrgChoice struct {
	ID      uuid.UUID
	Slug    string
	Name    string
	Blocked bool // la organización exige aprobar aplicaciones de terceros y esta no está aprobada
}

// OrgChoices lista las organizaciones de la persona que puede ver y marca las que la política deja fuera para esta aplicación.
func (s *Service) OrgChoices(ctx context.Context, actor authz.Actor, app store.OauthApp) ([]OrgChoice, error) {
	rows, err := s.q.ListOrgsForUser(ctx, actor.ID)
	if err != nil {
		return nil, err
	}
	var out []OrgChoice
	for _, o := range rows {
		if !s.az.Can(ctx, actor, authz.OrgRead, authz.OrgRes(o.ID)) {
			continue
		}
		blocked, err := s.orgBlocks(ctx, o.ID, app)
		if err != nil {
			return nil, err
		}
		out = append(out, OrgChoice{ID: o.ID, Slug: o.Slug, Name: o.Name, Blocked: blocked})
	}
	return out, nil
}

// orgBlocks dice si la política de la organización deja fuera a esa aplicación.
func (s *Service) orgBlocks(ctx context.Context, org uuid.UUID, app store.OauthApp) (bool, error) {
	if removed, err := s.removedFromOrg(ctx, org, app.ID); err != nil || removed { // una dueña la quitó, con o sin política
		return removed, err
	}
	if app.OwnerOrgID != nil && *app.OwnerOrgID == org {
		return false, nil
	}
	st, err := s.q.GetOAuthOrgSettings(ctx, org)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	if !st.RequireApproval {
		return false, nil
	}
	approved, err := s.q.ListOAuthOrgApps(ctx, org)
	if err != nil {
		return false, err
	}
	for _, a := range approved {
		if a.AppID == app.ID {
			return false, nil
		}
	}
	return true, nil
}

// Approve registra el consentimiento y devuelve la dirección a la que mandar a la persona, con el código de un solo uso (60 s).
// Comprueba otra vez todo lo que decide la persona: no se fía de lo que traiga el formulario.
func (s *Service) Approve(ctx context.Context, c accounts.Caller, a Authorization, sel Selection) (string, error) {
	if c.Actor.IsAnonymous() || !c.Actor.IsHuman() || c.Actor.Token != nil || c.Actor.Disabled {
		return "", refuse(accounts.KindForbidden, textos.CuentasOauthSoloPersonaAutoriza)
	}
	orgs, projects, err := s.checkSelection(ctx, c, a, sel)
	if err != nil {
		return "", err
	}
	scopes, ok := s.withExtras(a, sel.Extra)
	if !ok {
		return "", bad(textos.CuentasOauthPermisoNoConcedible)
	}
	raw := secret.New(PrefixCode, secretLen)
	code := store.CreateOAuthCodeParams{CodeHash: secret.Hash(raw), AppID: a.App.ID, UserID: c.Actor.ID, Scopes: scopes,
		OrgIds: uuidsOrNil(orgs), ProjectIds: uuidsOrNil(projects), Resource: a.Resource, RedirectUri: a.RedirectURI, CodeChallenge: a.Challenge,
		ExpiresAt: s.ts(CodeTTL)}
	// El cerrojo de acceso de lo elegido y, con él, otra vez: el código no puede nombrar algo de donde están sacando a la persona.
	err = s.tx(ctx, func(q *store.Queries) error {
		if err := accounts.LockAccess(ctx, q, orgs, projects, c.Actor.ID); err != nil {
			return err
		}
		if err := stillReaches(ctx, q, c.Actor, orgs, projects); err != nil {
			return err
		}
		_, err := q.CreateOAuthCode(ctx, code)
		return err
	})
	if err != nil {
		return "", err
	}
	_ = s.q.PruneOAuthCodes(ctx)
	_ = s.q.PruneOAuthTokens(ctx)
	_ = s.q.PruneDynamicOAuthApps(ctx)
	return addParams(a.RedirectURI, map[string]string{"code": raw, "state": a.State, "iss": s.Issuer}), nil
}

// stillReaches comprueba, con las consultas de la transacción de q, que la persona sigue alcanzando todo lo elegido.
func stillReaches(ctx context.Context, q *store.Queries, actor authz.Actor, orgs, projects []uuid.UUID) error {
	az := authz.New(q)
	gone := refuse(accounts.KindForbidden, textos.CuentasOauthAccesoCambio)
	if ok, err := accounts.Active(ctx, q, actor.ID); err != nil {
		return err
	} else if !ok {
		return gone
	}
	for _, id := range orgs {
		if !az.Can(ctx, actor, authz.OrgRead, authz.OrgRes(id)) {
			return gone
		}
	}
	for _, id := range projects {
		p, err := q.GetProjectByID(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !az.Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(p)) {
			return gone
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// checkSelection valida lo que la persona eligió. Todo lo elegido tiene que ser suyo (nada de ids ajenos) y no estar fuera por la
// política de su organización.
func (s *Service) checkSelection(ctx context.Context, c accounts.Caller, a Authorization, sel Selection) (orgs, projects []uuid.UUID, err error) {
	if sel.All {
		return nil, nil, nil
	}
	if len(sel.OrgIDs)+len(sel.ProjectIDs) == 0 {
		return nil, nil, bad(textos.CuentasOauthEligeAlgo)
	}
	if len(sel.OrgIDs) > 100 || len(sel.ProjectIDs) > 200 {
		return nil, nil, bad(textos.CuentasOauthElegisteDemasiados)
	}
	blockedMsg := func(name string) error {
		s.au.Log(ctx, audit.Event{Action: audit.OAuthGrantBlocked, ResourceKind: "oauth_app", ResourceID: a.App.ID.String(), Result: audit.Denied, IP: c.IP,
			Detail: map[string]any{"aplicación": a.App.Name, "cliente": a.App.ClientID}}.By(c.Actor)) // idioma: no
		return badWith(func(ctx context.Context) string { return textos.CuentasOauthOrgExigeAprobar.T(ctx, name, a.App.Name) })
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range sel.OrgIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		if !s.az.Can(ctx, c.Actor, authz.OrgRead, authz.OrgRes(id)) {
			return nil, nil, bad(textos.CuentasOauthOrgElegidaAjena)
		}
		blocked, err := s.orgBlocks(ctx, id, a.App)
		if err != nil {
			return nil, nil, err
		}
		if blocked {
			name := id.String()
			if o, err := s.q.GetOrg(ctx, id); err == nil {
				name = o.Name
			}
			return nil, nil, blockedMsg(name)
		}
		orgs = append(orgs, id)
	}
	seenP := map[uuid.UUID]bool{}
	for _, id := range sel.ProjectIDs {
		if seenP[id] {
			continue
		}
		seenP[id] = true
		p, err := s.q.GetProjectByID(ctx, id)
		if err != nil || !s.az.Can(ctx, c.Actor, authz.ProjectRead, authz.ProjectRes(p)) {
			return nil, nil, bad(textos.CuentasOauthProyectoElegidoAjeno)
		}
		blocked, err := s.orgBlocks(ctx, p.OrgID, a.App)
		if err != nil {
			return nil, nil, err
		}
		if blocked {
			name := p.OrgID.String()
			if o, err := s.q.GetOrg(ctx, p.OrgID); err == nil {
				name = o.Name
			}
			return nil, nil, blockedMsg(name)
		}
		projects = append(projects, id)
	}
	return orgs, projects, nil
}

// Deny registra que la persona rechazó la aplicación y devuelve la dirección con access_denied.
func (s *Service) Deny(ctx context.Context, c accounts.Caller, a Authorization) string {
	s.au.Log(ctx, audit.Event{Action: audit.OAuthGrantDenied, ResourceKind: "oauth_app", ResourceID: a.App.ID.String(), IP: c.IP,
		Detail: map[string]any{"aplicación": a.App.Name, "cliente": a.App.ClientID}}.By(c.Actor)) // idioma: no
	return s.FailureURL(&AuthFailure{Code: "access_denied", Desc: "La persona no autorizó la aplicación.", RedirectURI: a.RedirectURI, State: a.State}) // idioma: no
}
