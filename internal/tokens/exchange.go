package tokens

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/scope"
	"jighub/internal/store"
)

// Tipos de token de RFC 8693.
const (
	GrantTokenExchange = "urn:ietf:params:oauth:grant-type:token-exchange"
	TypeAccessToken    = "urn:ietf:params:oauth:token-type:access_token"
	TypeJWT            = "urn:ietf:params:oauth:token-type:jwt"
)

// scopeOps relaciona las operaciones de jigd con las acciones de jighub. El alcance de un token hacia jigd lista, por
// proyecto de jig, las operaciones que la persona o el agente puede hacer ahora mismo.
//
// `approve` tampoco: jigd no sabe quién puso algo en un cambio retenido, así que aprobar solo se hace en jighub (web o API),
// donde approvals.Standing lo mira.
//
// `note` no está, a propósito: en jigd deja abrir notas `review-concern` (que bloquean) y cerrar las de otros con
// `resolve:<id>`, y jighub comenta también quien solo ve un proyecto por ser público. Las revisiones se escriben en jighub,
// con el rol que pide cada una.
var scopeOps = []struct {
	op  string
	act authz.Action
}{
	{scope.Read, authz.ProjectRead},
	{scope.Land, authz.ProjectLand},
}

// OAuthError es un error de la respuesta del endpoint (RFC 6749 §5.2).
type OAuthError struct {
	Status int
	Code   string
	Desc   string
}

func (e *OAuthError) Error() string { return e.Code + ": " + e.Desc }

func oerr(status int, code, desc string) *OAuthError { return &OAuthError{status, code, desc} }

// ExchangeRequest son los parámetros del intercambio de tokens (RFC 8693).
type ExchangeRequest struct {
	GrantType          string
	SubjectToken       string
	SubjectTokenType   string
	Audience           string
	Scope              string
	Org                string // solo CI: la organización de jighub cuyas políticas se miran (`jighub_org`)
	Project            string // solo CI: el proyecto (`jighub_project`); sin él solo se miran las políticas de toda la organización
	RequestedTokenType string
	DPoP               string // cabecera DPoP, si vino
	IP                 string
}

// ExchangeResponse es la respuesta del intercambio.
type ExchangeResponse struct {
	AccessToken     string `json:"access_token"`
	IssuedTokenType string `json:"issued_token_type"`
	TokenType       string `json:"token_type"`
	ExpiresIn       int    `json:"expires_in"`
	Scope           string `json:"scope"`
}

// Exchanger cambia un token largo por un JWT corto para un jigd concreto.
type Exchanger struct {
	Issuer      string   // origen público de jighub (iss)
	Audiences   []string // los jigd para los que se emite (aud); uno solo es el caso normal
	RequireDPoP bool     // exige DPoP en el intercambio (jigd lo exige por defecto en su lado: dpop = "required")
	// JigdProjects lista los proyectos que conoce el jigd destino. Hace falta para emitir `all:<op>`, que solo es verdad si la
	// persona puede esa operación en todos ellos.
	JigdProjects func(ctx context.Context) ([]string, error)
	// ProjectCreation dice si esta instalación deja crear proyectos de jigd a esa persona (`all:create`): en modo single quien
	// tenga permiso en una organización; en la nube solo el administrador. nil: nadie.
	ProjectCreation func(actor authz.Actor) bool
	// Allow limita las peticiones por IP; nil no limita.
	Allow func(ip string) bool
	// Outside dice si un agente está fuera de donde puede actuar (el de una organización privada, en otra): allí solo recibe
	// alcance de lectura. nil: nadie.
	Outside func(ctx context.Context, actor authz.Actor, org uuid.UUID) bool

	// CI, si no es nil, activa el intercambio del token OIDC de un trabajo de CI (ci.go): verifica los tokens contra sus emisores.
	CI CIVerifier

	ciPurge ciPurge
	ciAudit ciAuditCap // tope de rechazos apuntados por organización
	tokens  *Service
	keys    *Keyring
	dpop    *DPoPVerifier
	az      *authz.Authorizer
	q       store.Querier
	au      *audit.Recorder
	now     func() time.Time
}

// NewExchanger arma el intercambio. issuer es el origen público (BaseURL), sin barra final.
func NewExchanger(tokens *Service, keys *Keyring, az *authz.Authorizer, q store.Querier, issuer string, audiences []string) *Exchanger {
	return &Exchanger{
		Issuer: strings.TrimRight(issuer, "/"), Audiences: audiences, tokens: tokens, keys: keys, dpop: NewDPoPVerifier(pgReplay{q}), az: az, q: q,
		au: audit.New(q), now: time.Now,
	}
}

// TokenURL es la dirección del endpoint, la que debe llevar `htu` en una prueba DPoP.
func (e *Exchanger) TokenURL() string { return e.Issuer + "/oauth/token" }

func (e *Exchanger) audienceOK(a string) bool {
	for _, x := range e.Audiences {
		if x == a {
			return true
		}
	}
	return false
}

// MaxTokenBytes es el `max_token_bytes` por omisión de jigd: un token mayor lo rechaza entero.
const MaxTokenBytes = 8192

// ProjectsIn cuenta los proyectos distintos que nombra una lista de alcances.
func ProjectsIn(scopes []string) int {
	seen := map[string]bool{}
	for _, s := range scopes {
		if name, ok := scopeProject(s); ok {
			seen[name] = true
		}
	}
	return len(seen)
}

func scopeProject(s string) (string, bool) {
	parts := strings.Split(s, ":")
	if len(parts) != 3 || parts[0] != "project" {
		return "", false
	}
	return parts[1], true
}

// mint firma c. Si no le cabe a jigd, deja fuera proyectos enteros hasta que quepa: primero los que `user` no tiene por un rol
// propio, después los de organizaciones donde lo sumaron (antes los de las que creó, y luego los de las que aceptó) y, dentro
// de cada grupo, los que tiene desde hace menos. Así quien meta a otra persona en cientos de proyectos suyos no le desplaza los
// propios, ni los viejos ni los nuevos.
func (e *Exchanger) mint(ctx context.Context, c Claims, backer uuid.UUID, now time.Time) (string, Claims, error) {
	tok, out, err := e.keys.Mint(ctx, c, backer, now)
	if err != nil || len(tok) <= MaxTokenBytes {
		return tok, out, err
	}
	user, _ := uuid.Parse(c.UID) // un runner no tiene cuenta: con él manda el nombre
	rows, err := e.q.ProjectsOfOwn(ctx, user)
	if err != nil {
		return "", c, err
	}
	since, joined := map[string]time.Time{}, map[string]int32{}
	for _, r := range rows {
		since[r.JigdProject], joined[r.JigdProject] = r.Since.Time, r.Joined
	}
	all := strings.Fields(c.Scope)
	var names []string
	for _, s := range all {
		if name, ok := scopeProject(s); ok && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		ta, ownA := since[a]
		tb, ownB := since[b]
		switch {
		case ownA && !ownB:
			return -1
		case ownB && !ownA:
			return 1
		}
		return cmp.Or(cmp.Compare(joined[a], joined[b]), ta.Compare(tb), cmp.Compare(a, b))
	})
	keeping := func(n int) Claims {
		kept := map[string]bool{}
		for _, name := range names[:n] {
			kept[name] = true
		}
		var scopes []string
		for _, s := range all {
			if name, ok := scopeProject(s); !ok || kept[name] {
				scopes = append(scopes, s)
			}
		}
		less := c
		less.Scope = strings.Join(scopes, " ")
		return less
	}
	fit := sort.Search(len(names), func(i int) bool {
		tok, _, mintErr := e.keys.Mint(ctx, keeping(i+1), backer, now)
		return mintErr != nil || len(tok) > MaxTokenBytes
	})
	slog.WarnContext(ctx, "el token no le cabe a jigd: quedan proyectos fuera", "cuenta", c.Sub, "fuera", len(names)-fit)
	return e.keys.Mint(ctx, keeping(fit), backer, now)
}

// allowedScopes calcula lo que el actor puede hacer en cada proyecto: la intersección de sus derechos, el alcance de su
// token largo y la visibilidad. Nunca más de lo que authz.Can concede. `requested` es el `scope` del intercambio: un proyecto
// ajeno solo entra si ahí se pide por su nombre (o con `all:`).
func (e *Exchanger) allowedScopes(ctx context.Context, actor authz.Actor, requested string) ([]string, error) {
	named, every := map[string]bool{}, false
	for _, f := range strings.Fields(requested) {
		if name, ok := scopeProject(f); ok {
			named[name] = true
		}
		every = every || strings.HasPrefix(f, "all:")
	}
	return e.scopesFor(ctx, actor, true, func(jigdName string) bool { return every || named[jigdName] })
}

// scopesFor es allowedScopes; withAll=false deja fuera los alcances `all:<op>` y no consulta a jigd (la identidad de CI nunca los lleva).
//
// Un proyecto donde el actor no tiene un rol propio (lo ve por ser público, o porque administra la instalación) no entra, salvo
// que su token nombre proyectos o que `foreign` lo admita: cualquiera puede hacer proyectos, y con unas decenas ajenos el token de
// otra persona dejaría de caber. Un proyecto archivado es de solo lectura.
func (e *Exchanger) scopesFor(ctx context.Context, actor authz.Actor, withAll bool, foreign func(jigdName string) bool) ([]string, error) {
	projects, err := e.az.VisibleProjects(ctx, actor)
	if err != nil {
		return nil, err
	}
	rows, err := e.q.ProjectsOfOwn(ctx, actor.ID)
	if err != nil {
		return nil, err
	}
	own := map[uuid.UUID]bool{}
	for _, r := range rows {
		own[r.ID] = true
	}
	// Lo que jighub ya cerró y jig todavía no, y los nombres en duda, no entran en ningún token.
	closing, err := e.q.ListCutoffCloses(ctx)
	if err != nil {
		return nil, err
	}
	// En mantenimiento: el canje de CI llega aquí viendo solo la organización de su política, y el nombre lo puede tener en
	// duda otra.
	held, err := e.q.ListHeldJigdNames(rls.Maintenance(ctx, "alcance hacia jigd: los nombres en duda son de toda la instalación"))
	if err != nil {
		return nil, err
	}
	closing = append(closing, held...)
	var out []string
	can := map[string]map[string]bool{} // operación -> proyectos de jigd donde puede
	for _, p := range projects {
		// jigd no admitiría el nombre, o está cerrándose; o la fila está en duda.
		if !scope.ValidProject(p.JigdProject) || slices.Contains(closing, p.JigdProject) || p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
			continue
		}
		chosen := actor.Token != nil && len(actor.Token.ProjectIDs) > 0
		if !own[p.ID] && !chosen && (foreign == nil || !foreign(p.JigdProject)) {
			continue
		}
		outside := actor.Kind == "agent" && e.Outside != nil && e.Outside(ctx, actor, p.OrgID)
		for _, op := range scopeOps {
			if !e.az.Can(ctx, actor, op.act, authz.ProjectRes(p)) || (outside || p.ArchivedAt.Valid) && op.op != scope.Read {
				continue
			}
			if can[op.op] == nil {
				can[op.op] = map[string]bool{}
			}
			can[op.op][p.JigdProject] = true
			out = append(out, scope.Project(p.JigdProject, op.op))
		}
	}
	// `all:<op>` vale para todos los proyectos y para las operaciones del servidor entero: solo se emite si la persona puede esa
	// operación en todos los proyectos de ese jigd (entonces es verdad). Sin saber qué proyectos tiene jigd, no se emite.
	if withAll && e.JigdProjects != nil {
		if names, err := e.JigdProjects(ctx); err == nil && len(names) > 0 {
			for op, have := range can {
				every := true
				for _, name := range names {
					every = every && have[name]
				}
				if every {
					out = append(out, scope.All(op))
				}
			}
		}
	}
	if withAll && e.mayCreate(ctx, actor) {
		out = append(out, scope.All(scope.Create))
	}
	sort.Strings(out)
	return out, nil
}

// mayCreate dice si el actor puede crear proyectos en jigd: lo permite la instalación, el alcance de su token incluye
// org.project.create y Can() se lo concede en alguna organización.
func (e *Exchanger) mayCreate(ctx context.Context, actor authz.Actor) bool {
	if e.ProjectCreation == nil || !e.ProjectCreation(actor) {
		return false
	}
	var ids []uuid.UUID
	if actor.Admin {
		orgs, err := e.q.ListAllOrgs(ctx)
		if err != nil {
			return false
		}
		for _, o := range orgs {
			ids = append(ids, o.ID)
		}
	} else {
		orgs, err := e.q.ListOrgsForUser(ctx, actor.ID)
		if err != nil {
			return false
		}
		for _, o := range orgs {
			ids = append(ids, o.ID)
		}
	}
	for _, id := range ids {
		if e.az.Can(ctx, actor, authz.OrgProjectCreate, authz.OrgRes(id)) { // Can ya recorta por el alcance del token
			return true
		}
	}
	return false
}

func narrow(allowed []string, requested string) ([]string, error) {
	if strings.TrimSpace(requested) == "" {
		return allowed, nil
	}
	have := map[string]bool{}
	for _, a := range allowed {
		have[a] = true
	}
	seen := map[string]bool{}
	var out []string
	for _, r := range strings.Fields(requested) {
		var matches []string
		if have[r] {
			matches = []string{r}
		}
		if len(matches) == 0 && strings.HasSuffix(r, ":"+scope.Approve) {
			return nil, errors.New("no se emiten tokens para aprobar en jigd: aprueba el cambio retenido en jighub (web o API …/approvals/{id}/approve)")
		}
		if len(matches) == 0 {
			return nil, errors.New("el alcance «" + r + "» no está permitido para ese token")
		}
		for _, m := range matches {
			if !seen[m] {
				seen[m] = true
				out = append(out, m)
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// Backer es la persona que responde por lo que hace quien actúa además de él mismo: quien emitió su token largo.
func Backer(actor authz.Actor) uuid.UUID {
	if actor.Token == nil || actor.Token.Issuer == nil {
		return uuid.Nil
	}
	return *actor.Token.Issuer
}

// AccountClaims es lo que dice un token de su titular: quién es, qué persona hay detrás y quién responde. El emisor hacia jigd
// (internal/jigdauth) usa lo mismo.
func AccountClaims(ctx context.Context, q interface {
	GetUser(ctx context.Context, id uuid.UUID) (store.User, error)
}, owner store.User) Claims {
	claims := Claims{
		Sub: owner.Handle, UID: owner.ID.String(), Handle: owner.Handle, Kind: owner.Kind, Human: owner.Handle,
		// Una persona responde por sí misma: jig guarda ese id, verificado, en la ficha de sus lands, y así jighub sabe que son suyos
		// aunque cambie de nombre (internal/autoria.Observar).
		Responsible: "user:" + owner.ID.String(),
	}
	if owner.Kind == "agent" {
		claims.Human, claims.Responsible = "", ""
		switch {
		case owner.ResponsibleUserID != nil:
			claims.Responsible = "user:" + owner.ResponsibleUserID.String()
			if h, err := q.GetUser(ctx, *owner.ResponsibleUserID); err == nil {
				claims.Human = h.Handle
			}
		case owner.ResponsibleOrgID != nil:
			claims.Responsible = "org:" + owner.ResponsibleOrgID.String()
		}
	}
	return claims
}

func (e *Exchanger) accountClaims(ctx context.Context, owner store.User) Claims {
	claims := AccountClaims(ctx, e.q, owner)
	claims.Iss = e.Issuer
	return claims
}

// Exchange valida el token largo y emite el JWT corto. Nunca amplía derechos: el alcance sale del titular y del token.
func (e *Exchanger) Exchange(ctx context.Context, r ExchangeRequest) (ExchangeResponse, *OAuthError) {
	var zero ExchangeResponse
	reject := func(oe *OAuthError, why string) (ExchangeResponse, *OAuthError) {
		e.au.Log(ctx, audit.Event{Action: audit.TokenRejected, ResourceKind: "token", Result: audit.Denied, IP: r.IP, Detail: map[string]any{"motivo": why}})
		return zero, oe
	}
	if r.GrantType != GrantTokenExchange {
		return zero, oerr(400, "unsupported_grant_type", "usa grant_type="+GrantTokenExchange)
	}
	if r.SubjectToken == "" {
		return zero, oerr(400, "invalid_request", "falta subject_token")
	}
	if r.SubjectTokenType == TypeJWT { // el token OIDC de un trabajo de CI (ci.go)
		return e.exchangeCI(ctx, r)
	}
	if r.SubjectTokenType != "" && r.SubjectTokenType != TypeAccessToken {
		return zero, oerr(400, "invalid_request", "subject_token_type admitido: "+TypeAccessToken)
	}
	if r.RequestedTokenType != "" && r.RequestedTokenType != TypeAccessToken && r.RequestedTokenType != TypeJWT {
		return zero, oerr(400, "invalid_request", "requested_token_type admitido: access_token o jwt")
	}
	aud := r.Audience
	if aud == "" && len(e.Audiences) == 1 {
		aud = e.Audiences[0]
	}
	if aud == "" || !e.audienceOK(aud) {
		return zero, oerr(400, "invalid_target", "audience desconocida: indica el jigd para el que pides el token")
	}
	pr, err := e.tokens.Authenticate(ctx, r.SubjectToken, r.IP)
	if err != nil {
		if errors.Is(err, ErrInvalidToken) {
			return reject(oerr(400, "invalid_grant", "el token no es válido, venció o se revocó"), "token inválido")
		}
		return zero, oerr(500, "server_error", "no se pudo validar el token")
	}
	var jkt string
	switch {
	case r.DPoP != "":
		if jkt, err = e.dpop.Verify(ctx, r.DPoP, http.MethodPost, e.TokenURL()); err != nil {
			if !errors.Is(err, ErrDPoP) {
				return zero, oerr(500, "server_error", "no se pudo comprobar la prueba DPoP")
			}
			return reject(oerr(400, "invalid_dpop_proof", err.Error()), "dpop")
		}
	case e.RequireDPoP:
		return reject(oerr(400, "invalid_dpop_proof", "este servidor exige DPoP: envía la cabecera DPoP"), "dpop requerido")
	}
	allowed, err := e.allowedScopes(ctx, pr.Actor, r.Scope)
	if err != nil {
		return zero, oerr(500, "server_error", "no se pudo calcular el alcance")
	}
	scopes, err := narrow(allowed, r.Scope)
	if err != nil {
		return reject(oerr(400, "invalid_scope", err.Error()), "alcance")
	}
	owner, err := e.q.GetUser(ctx, pr.Actor.ID)
	if err != nil {
		return zero, oerr(500, "server_error", "no se pudo leer la cuenta")
	}
	now := e.now()
	claims := e.accountClaims(ctx, owner)
	claims.Aud, claims.ClientID, claims.Scope, claims.Nbf = aud, "pat:"+pr.Token.ID.String(), strings.Join(scopes, " "), now.Unix()
	if jkt != "" {
		claims.Cnf = &Cnf{JKT: jkt}
	}
	tok, claims, err := e.mint(ctx, claims, Backer(pr.Actor), now)
	if err != nil {
		return zero, oerr(500, "server_error", "no se pudo firmar el token")
	}
	e.au.Log(ctx, audit.Event{OrgID: owner.ResponsibleOrgID, ActorID: owner.ID, ActorKind: owner.Kind, TokenID: &pr.Token.ID, Action: audit.TokenExchanged,
		ResourceKind: "token", ResourceID: claims.Jti, IP: r.IP,
		Detail: map[string]any{"aud": aud, "alcances": len(scopes), "proyectos_fuera": ProjectsIn(scopes) - ProjectsIn(strings.Fields(claims.Scope)), "dpop": jkt != "", "vence": time.Unix(claims.Exp, 0).UTC().Format(time.RFC3339)}})
	typ, issued := "Bearer", TypeAccessToken
	if jkt != "" {
		typ = "DPoP"
	}
	if r.RequestedTokenType == TypeJWT {
		issued = TypeJWT
	}
	return ExchangeResponse{AccessToken: tok, IssuedTokenType: issued, TokenType: typ, ExpiresIn: int(AccessTTL / time.Second), Scope: claims.Scope}, nil
}

func writeJSON(w http.ResponseWriter, status int, v any, cache string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cache)
	if cache == "no-store" {
		w.Header().Set("Pragma", "no-cache")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// HandleToken es POST /oauth/token (intercambio de tokens, RFC 8693).
func (e *Exchanger) HandleToken(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if e.Allow != nil && !e.Allow(ip) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "slow_down", "error_description": "demasiadas peticiones; espera un minuto"}, "no-store")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "error_description": "usa Content-Type: application/x-www-form-urlencoded"}, "no-store")
		return
	}
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "error_description": "formulario ilegible"}, "no-store")
		return
	}
	aud := r.PostForm.Get("audience")
	if aud == "" {
		aud = r.PostForm.Get("resource") // RFC 8707
	}
	proofs := r.Header.Values("DPoP")
	if len(proofs) > 1 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_dpop_proof", "error_description": "más de una cabecera DPoP"}, "no-store")
		return
	}
	req := ExchangeRequest{
		GrantType: r.PostForm.Get("grant_type"), SubjectToken: r.PostForm.Get("subject_token"), SubjectTokenType: r.PostForm.Get("subject_token_type"),
		Audience: aud, Scope: r.PostForm.Get("scope"), Org: r.PostForm.Get("jighub_org"), Project: r.PostForm.Get("jighub_project"), RequestedTokenType: r.PostForm.Get("requested_token_type"), IP: ip,
	}
	if len(proofs) == 1 {
		req.DPoP = proofs[0]
	}
	resp, oe := e.Exchange(r.Context(), req)
	if oe != nil {
		if oe.Code == "invalid_dpop_proof" {
			w.Header().Set("WWW-Authenticate", `DPoP error="invalid_dpop_proof", algs="Ed25519 ES256"`)
		}
		writeJSON(w, oe.Status, map[string]string{"error": oe.Code, "error_description": oe.Desc}, "no-store")
		return
	}
	writeJSON(w, http.StatusOK, resp, "no-store")
}

// HandleJWKS es GET /.well-known/jwks.json.
func (e *Exchanger) HandleJWKS(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, e.keys.JWKS(r.Context()), "public, max-age=300")
}

// HandleMetadata es GET /.well-known/oauth-authorization-server (RFC 8414).
func (e *Exchanger) HandleMetadata(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                e.Issuer,
		"token_endpoint":                        e.TokenURL(),
		"jwks_uri":                              e.Issuer + "/.well-known/jwks.json",
		"grant_types_supported":                 []string{GrantTokenExchange},
		"response_types_supported":              []string{},
		"token_endpoint_auth_methods_supported": []string{"none"},
		"subject_token_types_supported":         e.subjectTypes(),
		"dpop_signing_alg_values_supported":     []string{AlgEd25519, AlgES256},
		"access_token_signing_alg_values":       []string{AlgEd25519},
	}, "public, max-age=300")
}

func (e *Exchanger) subjectTypes() []string {
	if e.CI != nil {
		return []string{TypeAccessToken, TypeJWT}
	}
	return []string{TypeAccessToken}
}

func clientIP(r *http.Request) string {
	h := r.RemoteAddr
	if i := strings.LastIndex(h, ":"); i > 0 {
		h = h[:i]
	}
	return strings.Trim(h, "[]")
}
