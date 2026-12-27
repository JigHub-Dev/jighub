package tokens

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/citrust"
	"jighub/internal/rls"
	"jighub/internal/sso"
	"jighub/internal/store"
)

// Identidad de CI: POST /oauth/token con subject_token_type=urn:ietf:params:oauth:token-type:jwt. El trabajo de CI presenta el
// token OIDC que le da su plataforma (GitHub Actions, GitLab CI…) y recibe un token corto de jighub como el agente que dice la
// política de confianza que casa (internal/citrust, internal/accounts/ci.go). Sin secretos guardados en el CI.
//
// El orden importa: primero se mira qué políticas hay para el emisor del token (sin creerle nada), luego se verifica la firma con
// las claves de ese emisor (solo de emisores que una persona dio de alta: no hay SSRF por un `iss` ajeno), se busca la política
// única que casa, se gasta el `jti` (una sola vez, en Postgres: también con varias réplicas) y por último se calcula el alcance:
// el menor entre lo que la política concede y lo que el agente puede de verdad. Nunca más que su titular.
//
// Al cliente solo le llega un error genérico de RFC 6749; el motivo exacto queda en la auditoría (ci.exchange, denied).

// CIVerifier verifica el token de un trabajo de CI contra las claves de su emisor.
type CIVerifier interface {
	VerifyWorkload(ctx context.Context, issuer, raw string, chk sso.WorkloadCheck) (sso.WorkloadToken, error)
}

// ciGrantMsg es la única explicación que recibe quien presenta un token de CI rechazado.
const ciGrantMsg = "el token de CI no es válido o no corresponde a ninguna política de confianza" // idioma: no: lo lee la API

// ciPurge limita el barrido de `jti` vencidos a uno por minuto y proceso.
type ciPurge struct {
	mu   sync.Mutex
	last time.Time
}

func (p *ciPurge) due(now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if now.Sub(p.last) < time.Minute {
		return false
	}
	p.last = now
	return true
}

// ciAuditPerHour es cuántos rechazos de CI por hora se apuntan en la auditoría de una organización (por proceso).
const ciAuditPerHour = 60

type ciAuditCap struct {
	mu    sync.Mutex
	since time.Time
	n     map[uuid.UUID]int
}

func (c *ciAuditCap) take(org uuid.UUID, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n == nil || now.Sub(c.since) >= time.Hour {
		c.since, c.n = now, map[uuid.UUID]int{}
	}
	c.n[org]++
	return c.n[org] <= ciAuditPerHour
}

func (e *Exchanger) exchangeCI(ctx context.Context, r ExchangeRequest) (ExchangeResponse, *OAuthError) {
	var zero ExchangeResponse
	// La organización nombrada, solo cuando el token ya demostró ser para ella (firma y audiencia): el nombre lo escribe cualquiera.
	var named *uuid.UUID
	deny := func(why string, pol *store.TrustPolicy, extra map[string]any) (ExchangeResponse, *OAuthError) {
		detail := map[string]any{"motivo": why}
		for k, v := range extra {
			detail[k] = v
		}
		ev := audit.Event{OrgID: named, Action: audit.CIExchange, ResourceKind: "trust_policy", Result: audit.Denied, IP: r.IP, Detail: detail}
		if pol != nil {
			ev.OrgID, ev.ResourceID = &pol.OrgID, pol.ID.String()
			detail["politica"] = pol.Name
		}
		// Con su propio repositorio cualquiera firma un token con la audiencia que quiera: lo que va a la auditoría de una
		// organización tiene además tope.
		if ev.OrgID == nil || e.ciAudit.take(*ev.OrgID, e.now()) {
			e.au.Log(ctx, ev)
		}
		return zero, oerr(400, "invalid_grant", ciGrantMsg)
	}
	if e.CI == nil {
		return zero, oerr(400, "invalid_request", "subject_token_type admitido: "+TypeAccessToken)
	}
	if r.SubjectToken == "" {
		return zero, oerr(400, "invalid_request", "falta subject_token")
	}
	if r.RequestedTokenType != "" && r.RequestedTokenType != TypeAccessToken && r.RequestedTokenType != TypeJWT {
		return zero, oerr(400, "invalid_request", "requested_token_type admitido: access_token o jwt") // idioma: no: lo lee la API
	}
	jigd := r.Audience
	if jigd == "" && len(e.Audiences) == 1 {
		jigd = e.Audiences[0]
	}
	registry := jigd == e.RegistryAudience() // publicar paquetes desde CI (ci_paquetes.go)
	if jigd == "" || !registry && !e.audienceOK(jigd) {
		return zero, oerr(400, "invalid_target", "audience desconocida: indica el jigd para el que pides el token") // idioma: no: lo lee la API
	}
	var jkt string
	switch {
	case registry && !e.RequireDPoP: // npm y curl no firman pruebas DPoP
	case registry: // y el token del registro es Bearer: donde se exige DPoP no se entrega
		return deny("dpop requerido: el registro de paquetes no lo admite", nil, nil) // idioma: no: lo lee la API
	case r.DPoP != "":
		var err error
		if jkt, err = e.dpop.Verify(ctx, r.DPoP, http.MethodPost, e.TokenURL()); err != nil {
			if !errors.Is(err, ErrDPoP) {
				return zero, oerr(500, "server_error", "no se pudo comprobar la prueba DPoP") // idioma: no: lo lee la API
			}
			return deny("dpop", nil, nil)
		}
	case e.RequireDPoP:
		return deny("dpop requerido", nil, nil)
	}
	now := e.now()
	if e.ciPurge.due(now) {
		_, _ = e.q.PurgeTrustJTIs(ctx)
	}
	iss, ok := sso.PeekIssuer(r.SubjectToken)
	if !ok {
		return deny("no es un JWT", nil, nil) // idioma: no: lo lee la API
	}
	org := strings.ToLower(strings.TrimSpace(r.Org))
	if org == "" {
		return zero, oerr(400, "invalid_request", "falta jighub_org: el nombre de tu organización en jighub") // idioma: no: lo lee la API
	}
	r.Org, r.Project = e.currentNames(ctx, org, strings.ToLower(strings.TrimSpace(r.Project)))
	org = r.Org
	known, err := e.q.CIIssuerAudiences(ctx, store.CIIssuerAudiencesParams{OrgSlug: org, Issuer: iss})
	if err != nil {
		return zero, oerr(500, "server_error", "no se pudo leer las políticas") // idioma: no: lo lee la API
	}
	pols, err := e.q.ListCIPoliciesForExchange(ctx, store.ListCIPoliciesForExchangeParams{OrgSlug: org, Issuer: iss,
		ProjectSlug: strings.ToLower(strings.TrimSpace(r.Project))})
	if err != nil {
		return zero, oerr(500, "server_error", "no se pudo leer las políticas") // idioma: no: lo lee la API
	}
	// Solo se llama a un emisor que alguien de esa organización dio de alta.
	if len(known) == 0 {
		return deny("emisor sin políticas", nil, map[string]any{"emisor": iss}) // idioma: no: lo lee la API
	}
	tok, err := e.CI.VerifyWorkload(ctx, iss, r.SubjectToken, sso.WorkloadCheck{Now: now})
	if err != nil {
		return deny("token no verificado: "+short(err.Error()), nil, map[string]any{"emisor": iss}) // idioma: no: lo lee la API
	}
	for _, k := range known {
		if inList(tok.Audience, k.Audience) {
			named = &k.OrgID
		}
	}
	// Solo cuentan las que hoy valen: una sin nadie que responda no puede hacer ambiguas a las demás.
	var hits []ciHit
	why := "ninguna política casa" // idioma: no: lo lee la API
	var broken *store.TrustPolicy
	for _, p := range pols {
		var cond citrust.Conditions
		if json.Unmarshal(p.Conditions, &cond) != nil || cond.Validate(citrust.KindOf(p.Issuer)) != nil {
			continue // una política mal formada no casa con nada
		}
		if !inList(tok.Audience, p.Audience) || !cond.Match(tok.Claims) {
			continue
		}
		hit, reason, err := e.ciCheck(rls.WithOrg(ctx, p.OrgID), p)
		if err != nil {
			return zero, oerr(500, "server_error", "no se pudo comprobar la política") // idioma: no: lo lee la API
		}
		if reason != "" {
			why, broken = reason, &p
			continue
		}
		hits = append(hits, hit)
	}
	// La de toda la organización (de una dueña) manda sobre la del proyecto: quien mantiene un proyecto no la suplanta ni la
	// vuelve ambigua.
	if slices.ContainsFunc(hits, func(h ciHit) bool { return h.policy.ProjectID == nil }) {
		hits = slices.DeleteFunc(hits, func(h ciHit) bool { return h.policy.ProjectID != nil })
	}
	switch len(hits) {
	case 0:
		return deny(why, broken, map[string]any{"emisor": iss, "sub": short(tok.Subject)})
	case 1:
	default:
		return deny("varias políticas casan: hacen falta políticas que no se solapen", nil, map[string]any{"emisor": iss, "sub": short(tok.Subject), "casan": len(hits)}) // idioma: no: lo lee la API
	}
	pol, agent, owner := hits[0].policy, hits[0].agent, hits[0].owner
	ctx = rls.WithOrg(ctx, pol.OrgID) // desde aquí solo se ve esta organización
	// El `jti` se gasta antes de calcular nada: dos peticiones a la vez con el mismo token, una sola pasa (clave primaria).
	n, err := e.q.UseTrustJTI(ctx, store.UseTrustJTIParams{Issuer: iss, Jti: tok.JTI, OrgID: pol.OrgID, PolicyID: &pol.ID,
		ExpiresAt: pgtype.Timestamptz{Time: tok.Expiry.Add(sso.WorkloadSkew), Valid: true}})
	if err != nil {
		return zero, oerr(500, "server_error", "no se pudo registrar el token") // idioma: no: lo lee la API
	}
	if n == 0 {
		return deny("token ya usado (jti repetido)", &pol, map[string]any{"sub": short(tok.Subject)}) // idioma: no: lo lee la API
	}
	perms := map[authz.Action]bool{}
	for _, p := range pol.Permissions {
		if a := authz.Action(p); citrust.IsGrantable(a) {
			perms[a] = true
		}
	}
	// El trabajo de CI actúa en nombre de quien creó la política: con un agente de organización, authz exige que esa persona
	// siga pudiendo administrarlo (uuid.Nil, sin creadora, no vale).
	issuer := uuid.Nil
	if pol.CreatedBy != nil {
		issuer = *pol.CreatedBy
	}
	ts := authz.TokenScope{ID: pol.ID, Permissions: perms, Issuer: &issuer}
	if pol.ProjectID != nil {
		ts.ProjectIDs = map[uuid.UUID]bool{*pol.ProjectID: true}
	} else {
		projects, err := e.q.ListProjects(ctx, pol.OrgID)
		if err != nil {
			return zero, oerr(500, "server_error", "no se pudo calcular el alcance") // idioma: no: lo lee la API
		}
		ts.ProjectIDs = map[uuid.UUID]bool{}
		for _, p := range projects {
			ts.ProjectIDs[p.ID] = true
		}
	}
	if registry {
		return e.registryToken(ctx, r, pol, agent, owner, ts, issuer, short(tok.Subject))
	}
	var allowed []string
	if len(ts.ProjectIDs) > 0 { // sin proyectos, TokenScope vacío significaría «todos»: no se llama
		if allowed, err = e.scopesFor(ctx, authz.ActorOf(agent).WithToken(ts), false, false, nil, nil); err != nil {
			return zero, oerr(500, "server_error", "no se pudo calcular el alcance") // idioma: no: lo lee la API
		}
	}
	scopes, err := narrow(allowed, asAllowed(r.Scope, allowed))
	if err != nil { // lo pedido no cabe en la política ni en lo que el agente puede: sin decir cuál es la política ni qué tiene
		deny("alcance pedido fuera de lo que la política concede", &pol, nil)                              // idioma: no: lo lee la API
		return zero, oerr(400, "invalid_scope", "el alcance pedido no está permitido para esta identidad") // idioma: no: lo lee la API
	}
	if len(scopes) == 0 {
		if cut, err := e.az.TokenCut(ctx, authz.ActorOf(agent).WithToken(ts), pol.OrgID); err == nil && cut {
			return deny("la política no entra en la organización: espera que quien es dueño la apruebe, o se le quitó el acceso", &pol, nil) // idioma: no: lo lee la API
		}
		return deny("el agente no puede nada ahora mismo en lo que cubre la política", &pol, nil) // idioma: no: lo lee la API
	}
	ttl := time.Duration(pol.TtlSeconds) * time.Second
	if ttl < citrust.MinTTL || ttl > citrust.MaxTTL {
		ttl = citrust.DefaultTTL
	}
	claims := Claims{
		Iss: e.Issuer, Sub: agent.Handle, UID: agent.ID.String(), Aud: jigd, ClientID: "ci:" + pol.ID.String(), Scope: strings.Join(scopes, " "),
		Handle: agent.Handle, Kind: "agent", Human: owner.human, Responsible: owner.responsible, Nbf: now.Unix(), Exp: now.Add(ttl).Unix(),
	}
	if jkt != "" {
		claims.Cnf = &Cnf{JKT: jkt}
	}
	signed, claims, err := e.mint(ctx, claims, issuer, now)
	if err != nil {
		return zero, oerr(500, "server_error", "no se pudo firmar el token") // idioma: no: lo lee la API
	}
	_ = e.q.TouchTrustPolicy(ctx, pol.ID)
	e.au.Log(ctx, audit.Event{OrgID: &pol.OrgID, ActorID: agent.ID, ActorKind: "agent", Action: audit.CIExchange, ResourceKind: "trust_policy", ResourceID: pol.ID.String(), IP: r.IP,
		Detail: map[string]any{"politica": pol.Name, "emisor": iss, "sub": short(tok.Subject), "jti": short(tok.JTI), "aud": jigd, "alcances": len(scopes), "dpop": jkt != "",
			"vence": time.Unix(claims.Exp, 0).UTC().Format(time.RFC3339)}})
	typ, issued := "Bearer", TypeAccessToken
	if jkt != "" {
		typ = "DPoP"
	}
	if r.RequestedTokenType == TypeJWT {
		issued = TypeJWT
	}
	return ExchangeResponse{AccessToken: signed, IssuedTokenType: issued, TokenType: typ, ExpiresIn: int(claims.Exp - claims.Iat), Scope: claims.Scope, account: claims.UID}, nil
}

// ciHit es una política que casa y vale, con su agente y quien responde por él.
type ciHit struct {
	policy store.TrustPolicy
	agent  store.User
	owner  ciOwner
}

// ciCheck dice si la política vale ahora; reason no vacío es por qué no (va a la auditoría).
func (e *Exchanger) ciCheck(ctx context.Context, pol store.TrustPolicy) (ciHit, string, error) {
	agent, err := e.q.GetUser(ctx, pol.AgentID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (agent.Kind != "agent" || agent.DisabledAt.Valid) {
		return ciHit{}, "el agente de la política no es válido", nil // idioma: no: lo lee la API
	}
	if err != nil {
		return ciHit{}, "", err
	}
	owner, ok := e.agentOwner(ctx, agent, pol.OrgID)
	if !ok {
		return ciHit{}, "el agente no tiene un responsable válido", nil // idioma: no: lo lee la API
	}
	if expired, err := citrust.Expire(ctx, e.q, e.az, pol); err != nil {
		return ciHit{}, "", err
	} else if expired {
		return ciHit{}, "quien responde por la política ya no puede: queda caducada hasta que alguien la confirme", nil // idioma: no: lo lee la API
	}
	ok, err = e.policyStands(ctx, pol, agent)
	if err != nil {
		return ciHit{}, "", err
	}
	if !ok {
		return ciHit{}, "quien responde por la política o por su agente ya no puede: hay que confirmarla", nil // idioma: no: lo lee la API
	}
	return ciHit{policy: pol, agent: agent, owner: owner}, "", nil
}

// policyStands comprueba en cada canje las dos puntas de la política: quien responde por ella (creada o confirmada) sigue
// pudiendo lo que hizo falta para crearla, y el responsable del agente sigue teniendo acceso a donde vale. Quien se va no deja
// una puerta abierta desde su CI.
func (e *Exchanger) policyStands(ctx context.Context, pol store.TrustPolicy, agent store.User) (bool, error) {
	if pol.CreatedBy == nil {
		return false, nil
	}
	u, err := e.q.GetUser(ctx, *pol.CreatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil || u.DisabledAt.Valid || u.Kind == "agent" {
		return false, err
	}
	by := authz.ActorOf(u)
	// Si la política sigue en pie es cosa de quién puede qué, no de la red del trabajo: la red recorta lo que se le da al
	// agente después (scopesFor).
	ctx = authz.WithoutOrigin(ctx)
	if !e.az.Can(ctx, by, authz.AgentManage, authz.AgentRes(agent)) {
		return false, nil
	}
	if pol.ProjectID == nil {
		// El rol del agente ya va topado por el de la persona responsable (authz): sin ella en la organización, ninguno.
		role, err := e.az.OrgRole(ctx, authz.ActorOf(agent), pol.OrgID)
		if err != nil || role == authz.RoleNone {
			return false, err
		}
		return e.az.Can(ctx, by, authz.OrgSettings, authz.OrgRes(pol.OrgID)), nil
	}
	p, err := e.q.GetProjectByID(ctx, *pol.ProjectID)
	if err != nil {
		return false, err
	}
	return e.az.Can(ctx, authz.ActorOf(agent), authz.ProjectRead, authz.ProjectRes(p)) &&
		e.az.Can(ctx, by, authz.ProjectSettings, authz.ProjectRes(p)), nil
}

type ciOwner struct{ human, responsible string }

// agentOwner comprueba que el agente responde ante alguien que existe y está activo: una persona, o la organización de la política.
func (e *Exchanger) agentOwner(ctx context.Context, agent store.User, org uuid.UUID) (ciOwner, bool) {
	switch {
	case agent.ResponsibleUserID != nil:
		h, err := e.q.GetUser(ctx, *agent.ResponsibleUserID)
		if err != nil || h.DisabledAt.Valid {
			return ciOwner{}, false
		}
		return ciOwner{human: h.Handle, responsible: "user:" + h.ID.String()}, true
	case agent.ResponsibleOrgID != nil && *agent.ResponsibleOrgID == org:
		return ciOwner{responsible: "org:" + org.String()}, true
	}
	return ciOwner{}, false
}

func inList(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// short acota un texto que viene de un token ajeno antes de guardarlo en la auditoría.
func short(s string) string {
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}

// currentNames cambia el nombre de antes de una organización o de un proyecto por el de ahora: están escritos en el flujo de
// CI, fuera de jighub, y cambiar de nombre no debe romperlo (docs/diseno/renombrar.md). Lo que no reconozca lo deja igual.
func (e *Exchanger) currentNames(ctx context.Context, org, project string) (string, string) {
	o, err := e.q.GetOrgBySlug(ctx, org)
	if errors.Is(err, pgx.ErrNoRows) {
		o, err = e.q.GetOrgByFormerSlug(ctx, org)
	}
	if err != nil {
		return org, project
	}
	if project == "" {
		return o.Slug, project
	}
	if _, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: o.ID, Slug: project}); errors.Is(err, pgx.ErrNoRows) {
		to, err := e.q.GetProjectRedirect(ctx, store.GetProjectRedirectParams{OrgID: o.ID, Slug: project})
		if err == nil && to != nil {
			// Solo si sigue en la organización: uno traspasado ya no es de sus políticas.
			if p, err := e.q.GetProjectByID(ctx, *to); err == nil && p.OrgID == o.ID {
				project = p.Slug
			}
		}
	}
	return o.Slug, project
}
