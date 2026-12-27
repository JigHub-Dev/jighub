// Package tokens emite y valida los tokens de jighub: los tokens largos de grano fino de personas y agentes
// (`jh_pat_…`, `jh_agt_…`), el token corto JWT hacia jigd (RFC 9068, Ed25519), su JWKS, el intercambio RFC 8693 y la
// prueba de posesión DPoP (RFC 9449).
//
// Un token largo se muestra una sola vez al crearlo; en la base solo queda su SHA-256. Siempre vence (30 días por
// defecto, 90 como máximo) y solo puede lo que su titular puede y lo que su alcance declara (ver authz).
package tokens

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/apiusage"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/diferido"
	"jighub/internal/idioma"
	"jighub/internal/quota"
	"jighub/internal/recuerdo"
	"jighub/internal/rls"
	"jighub/internal/secret"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// PrefixPerson y PrefixAgent son los prefijos reconocibles por los escáneres de secretos.
	PrefixPerson = "jh_pat_"
	PrefixAgent  = "jh_agt_"

	// DefaultTTL y MaxTTL son el vencimiento por defecto y el máximo de un token largo.
	DefaultTTL = 30 * 24 * time.Hour
	MaxTTL     = 90 * 24 * time.Hour
	// DefaultGrace es cuánto sigue valiendo el token viejo tras rotarlo, para dar tiempo a cambiar el nuevo.
	DefaultGrace = 24 * time.Hour

	secretLen = 40
)

// ErrInvalidToken se devuelve ante un token desconocido, vencido, revocado o de una cuenta desactivada. No dice cuál.
var ErrInvalidToken = errors.New("token no válido") // idioma: no: lo lee la API

// ErrAgentPaused es un token bueno de un agente en pausa. Envuelve ErrInvalidToken: quien no lo distingue lo rechaza igual.
var ErrAgentPaused = fmt.Errorf("%w: el agente está en pausa", ErrInvalidToken) // idioma: no: lo lee la API

// PausedMessage es lo que se le dice: que no pida otro token.
const PausedMessage = "Este agente está en pausa. La quita quien responde por él, en la web; no hace falta un token nuevo. No reintentes: para y dilo a quien te lanzó." // idioma: no: lo leen la API y MCP

// Service administra los tokens largos.
type Service struct {
	pool *pgxpool.Pool
	q    *store.Queries
	az   *authz.Authorizer
	au   *audit.Recorder
	now  func() time.Time
	// Quota limita los tokens vigentes de cada cuenta según el plan (modo cloud). nil: nada se limita.
	Quota *quota.Service
	// OAuth valida los tokens de acceso de las aplicaciones OAuth (`jh_oat_…`, internal/oauthsrv). nil: esos tokens no valen.
	OAuth OAuthAuthenticator
}

// OAuthAuthenticator autentica un token de acceso de una aplicación OAuth. Devuelve ErrInvalidToken ante uno desconocido, vencido,
// revocado o de una cuenta desactivada.
type OAuthAuthenticator interface {
	Authenticate(ctx context.Context, raw, ip string) (Principal, error)
}

// PrefixOAuthAccess es el prefijo de los tokens de acceso que emite el servidor OAuth de jighub.
const PrefixOAuthAccess = "jh_oat_"

// New crea el servicio.
func New(pool *pgxpool.Pool, az *authz.Authorizer) *Service {
	q := store.New(db.Joined{Pool: pool})
	return &Service{pool: pool, q: q, az: az, au: audit.New(q), now: time.Now}
}

// CreateInput describe el token pedido.
type CreateInput struct {
	Owner       store.User // la persona o el agente que usará el token
	Name        string
	Permissions []authz.Action
	ProjectIDs  []uuid.UUID // vacío: todos los proyectos a los que el titular tiene acceso
	TTL         time.Duration
	// Environments limita en qué entornos puede desplegar (nombres); vacío: en todos. Pide project.deploy entre los permisos.
	Environments []string
}

// maxEnvironments son los entornos a los que se limita un token como mucho.
const maxEnvironments = 10

var environmentName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

// limitedEnvironments lee a qué entornos se limita un token; nil si a ninguno. No mira que existan: un nombre que no hay solo
// resta.
func limitedEnvironments(written []string, perms []string) ([]string, error) {
	var out []string
	for _, w := range written {
		w = strings.ToLower(strings.TrimSpace(w))
		if w == "" || slices.Contains(out, w) {
			continue
		}
		if !environmentName.MatchString(w) {
			return nil, badWith(func(ctx context.Context) string { return textos.CuentasTokensEntornoMal.T(ctx, w) })
		}
		out = append(out, w)
	}
	if len(out) > maxEnvironments {
		return nil, badWith(func(ctx context.Context) string { return textos.CuentasTokensEntornosMax.T(ctx, maxEnvironments) })
	}
	if len(out) > 0 && !slices.Contains(perms, string(authz.ProjectDeploy)) {
		return nil, bad(textos.CuentasTokensEntornosSinPermiso)
	}
	return out, nil
}

func prefixFor(u store.User) string {
	if u.Kind == "agent" {
		return PrefixAgent
	}
	return PrefixPerson
}

// authorize comprueba que quien pide puede gestionar los tokens de `owner`.
func (s *Service) authorize(ctx context.Context, c accounts.Caller, owner store.User) error {
	res, act := authz.UserRes(owner.ID), authz.TokenManage
	if owner.Kind == "agent" {
		res, act = authz.AgentRes(owner), authz.AgentManage
	}
	if s.az.Can(ctx, c.Actor, act, res) {
		return nil
	}
	s.au.Log(ctx, audit.Event{OrgID: owner.ResponsibleOrgID, Action: audit.AccessDenied, ResourceKind: "token", ResourceID: owner.Handle, Result: audit.Denied, IP: c.IP,
		Detail: map[string]any{"acción": string(act)}}.By(c.Actor)) // idioma: no: se guarda en la auditoría
	return refuse(accounts.KindForbidden, textos.CuentasTokensNoGestionas)
}

// Los «no» de este paquete son un *accounts.Error con el mensaje en español, que la web enseña con auth.Mensaje en el idioma de
// quien mira.
func refuse(kind accounts.Kind, text idioma.Texto) error {
	return &fixedRefusal{refusal{&accounts.Error{Kind: kind, Msg: text.En(idioma.ES)}, text.T}, text}
}

// refuseWith es refuse para un mensaje con datos.
func refuseWith(kind accounts.Kind, say func(context.Context) string) error {
	return &refusal{&accounts.Error{Kind: kind, Msg: say(spanish)}, say}
}

func bad(text idioma.Texto) error { return refuse(accounts.KindInvalid, text) }

func badWith(say func(context.Context) string) error { return refuseWith(accounts.KindInvalid, say) }

// spanish es el contexto de lo que leen la API, los registros y la auditoría.
var spanish = idioma.Con(context.Background(), string(idioma.ES))

// refusal deja que errors.As siga encontrando el *accounts.Error.
type refusal struct {
	err *accounts.Error
	say func(context.Context) string
}

func (r *refusal) Error() string                      { return r.err.Error() }
func (r *refusal) Unwrap() error                      { return r.err }
func (r *refusal) Mensaje(ctx context.Context) string { return r.say(ctx) }

// fixedRefusal es el refusal sin datos: también lo traduce idioma.Mensaje.
type fixedRefusal struct {
	refusal
	text idioma.Texto
}

// Texto es el mensaje en los dos idiomas.
func (r *fixedRefusal) Texto() idioma.Texto { return r.text }

// Create emite un token y devuelve su secreto (única vez que existe en claro).
func (s *Service) Create(ctx context.Context, c accounts.Caller, in CreateInput) (string, store.ApiToken, error) {
	if err := s.authorize(ctx, c, in.Owner); err != nil {
		return "", store.ApiToken{}, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 80 {
		return "", store.ApiToken{}, bad(textos.CuentasTokensPonNombre)
	}
	perms, err := normalizePerms(in.Permissions)
	if err != nil {
		return "", store.ApiToken{}, err
	}
	environments, err := limitedEnvironments(in.Environments, perms)
	if err != nil {
		return "", store.ApiToken{}, err
	}
	ttl, err := s.createTTL(ctx, in.Owner, in.ProjectIDs, in.TTL)
	if err != nil {
		return "", store.ApiToken{}, err
	}
	if ttl < time.Hour || ttl > MaxTTL {
		return "", store.ApiToken{}, badWith(func(ctx context.Context) string {
			return textos.CuentasTokensVencimiento.T(ctx, int(MaxTTL.Hours()/24))
		})
	}
	// El agente de una organización puede tener roles fuera de ella, y la petición solo ve una: se mira viendo las de la lista.
	seen := ctx
	if in.Owner.ResponsibleOrgID != nil && len(in.ProjectIDs) > 0 {
		all := rls.Maintenance(ctx, "token de un agente de organización: de qué organizaciones son los proyectos de la lista") // idioma: no: motivo para los registros
		orgs, err := orgsReached(all, s.q, *in.Owner.ResponsibleOrgID, in.ProjectIDs, agentReach{})
		if err != nil {
			return "", store.ApiToken{}, err
		}
		seen = seeing(ctx, orgs)
	}
	for _, id := range in.ProjectIDs {
		p, err := s.q.GetProjectByID(seen, id)
		if err != nil || !s.az.Can(seen, c.Actor, authz.ProjectRead, authz.ProjectRes(p)) {
			return "", store.ApiToken{}, bad(textos.CuentasTokensProyectoSinAcceso)
		}
	}
	raw, tok, err := s.insert(ctx, c, in.Owner, name, perms, in.ProjectIDs, environments, ttl, nil, 0, audit.TokenCreated)
	return raw, tok, err
}

func (s *Service) insert(ctx context.Context, c accounts.Caller, owner store.User, name string, perms []string, projects []uuid.UUID, environments []string, ttl time.Duration, rotatedFrom *uuid.UUID, grace time.Duration, action string) (string, store.ApiToken, error) {
	if err := ownPersonal(c, owner, perms); err != nil {
		return "", store.ApiToken{}, err
	}
	raw := secret.New(prefixFor(owner), secretLen)
	var tok store.ApiToken
	err := func() error {
		// Las organizaciones que el token de un agente de organización alcanza, también fuera de la suya. Antes de la
		// transacción, que nace viéndolas: el alcance de filas de la petición solo trae una.
		ctx := ctx
		var orgs []uuid.UUID
		if owner.ResponsibleOrgID != nil {
			all := rls.Maintenance(ctx, "token de un agente de organización: todo lo que alcanza") // idioma: no: motivo para los registros
			reach, err := readReach(all, s.q, owner.ID)
			if err != nil {
				return err
			}
			if orgs, err = orgsReached(all, s.q, *owner.ResponsibleOrgID, projects, reach); err != nil {
				return err
			}
			ctx = seeing(ctx, orgs)
		}
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		q := store.New(tx)
		if projects, err = s.stillAllowed(ctx, q, c, owner, projects, rotatedFrom, orgs); err != nil {
			return err
		}
		if rotatedFrom == nil { // rotar reemplaza un token: no suma uno
			if err := s.Quota.CheckTokens(ctx, q, owner); err != nil {
				return accounts.AsQuotaError(err)
			}
		}
		by := c.Actor.ID
		var ids []uuid.UUID
		if len(projects) > 0 {
			ids = projects
		}
		if tok, err = q.CreateToken(ctx, store.CreateTokenParams{
			UserID: owner.ID, Name: name, Prefix: raw[:len(prefixFor(owner))+4], TokenHash: secret.Hash(raw), Permissions: perms, ProjectIds: ids,
			CreatedBy: &by, ExpiresAt: pgtype.Timestamptz{Time: s.now().Add(ttl), Valid: true}, RotatedFrom: rotatedFrom,
			DeployEnvironments: environments,
		}); err != nil {
			return err
		}
		if rotatedFrom != nil { // el viejo se acorta aquí mismo: o hay token nuevo y el viejo vence pronto, o no pasó nada
			if err := q.ShortenTokenExpiry(ctx, store.ShortenTokenExpiryParams{ID: *rotatedFrom, ExpiresAt: pgtype.Timestamptz{Time: s.now().Add(grace), Valid: true}}); err != nil {
				return err
			}
		}
		if err := audit.Write(ctx, q, audit.Event{OrgID: owner.ResponsibleOrgID, Action: action, ResourceKind: "token", ResourceID: tok.ID.String(), IP: c.IP,
			Detail: map[string]any{"titular": owner.Handle, "nombre": name, "permisos": perms, "proyectos": len(projects), "entornos": environments, "vence": tok.ExpiresAt.Time.Format(time.RFC3339)}}.By(c.Actor)); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}()
	if err != nil {
		accounts.QuotaRejected(ctx, s.q, err, audit.Event{ResourceKind: "token", ResourceID: owner.Handle, IP: c.IP}.By(c.Actor))
		return "", store.ApiToken{}, err
	}
	accounts.MailPendingApproval(ctx, s.q, tok.ID)
	return raw, tok, nil
}

// agentReach es lo que un agente de organización tiene por sus roles: en proyectos (directo o de equipo) y el de miembro en cada
// organización, que da los internos.
type agentReach struct {
	agent    uuid.UUID
	projects []store.ListProjectAccessOfUserRow
	orgs     []store.ListOrgsForUserRow
}

func readReach(ctx context.Context, q *store.Queries, agent uuid.UUID) (r agentReach, err error) {
	r.agent = agent
	if r.projects, err = q.ListProjectAccessOfUser(ctx, &agent); err != nil {
		return r, err
	}
	r.orgs, err = q.ListOrgsForUser(ctx, agent)
	return r, err
}

// orgsReached son la organización responsable, las de esos proyectos y las de todo lo que hay en reach.
func orgsReached(ctx context.Context, q *store.Queries, responsible uuid.UUID, projects []uuid.UUID, reach agentReach) ([]uuid.UUID, error) {
	out := []uuid.UUID{responsible}
	for _, o := range reach.orgs {
		out = append(out, o.ID)
	}
	ids := slices.Clone(projects)
	for _, g := range reach.projects {
		ids = append(ids, g.ProjectID)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	for _, id := range slices.Compact(ids) {
		p, err := q.GetProjectByID(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, p.OrgID) {
			out = append(out, p.OrgID)
		}
	}
	return out, nil
}

// seeing es ctx viendo además esas organizaciones. En mantenimiento ya se ve todo.
func seeing(ctx context.Context, orgs []uuid.UUID) context.Context {
	sc := rls.From(ctx)
	if sc.Maintenance {
		return ctx
	}
	return rls.WithOrgs(ctx, append(sc.Orgs(), orgs...)...)
}

// admits falla si alguna de esas organizaciones deja hoy fuera a quien actúa: 2FA o passkey, SSO (con su sesión o con su
// token) o el tope de días de su credencial. El token del agente no pasa por nada de eso al usarse fuera de la suya.
func admits(ctx context.Context, az *authz.Authorizer, actor authz.Actor, orgs []uuid.UUID) error {
	for _, org := range orgs {
		why, err := az.Shuts(ctx, actor, org)
		if err != nil {
			return err
		}
		if why != "" {
			return refuseWith(accounts.KindForbidden, func(ctx context.Context) string { return textos.CuentasTokensOrgNoDeja.T(ctx, why) })
		}
	}
	return nil
}

// within falla si el agente tiene en algún sitio más de lo que actor tiene ahí.
func (r agentReach) within(ctx context.Context, az *authz.Authorizer, actor authz.Actor) error {
	above := refuse(accounts.KindForbidden, textos.CuentasTokensPorEncima)
	for _, g := range r.projects {
		mine, err := az.ProjectRole(ctx, actor, authz.Resource{Kind: authz.KindProject, ProjectID: g.ProjectID})
		if err != nil {
			return err
		}
		if !mine.AtLeast(authz.Role(g.Role)) {
			return above
		}
		if ok, err := az.CoversCustom(ctx, actor, r.agent, authz.Resource{Kind: authz.KindProject, ProjectID: g.ProjectID}); err != nil {
			return err
		} else if !ok {
			return above
		}
	}
	for _, o := range r.orgs {
		mine, err := az.OrgRole(ctx, actor, o.ID)
		if err != nil {
			return err
		}
		if !mine.AtLeast(authz.Role(o.Role)) {
			return above
		}
	}
	return nil
}

// stillAllowed toma el cerrojo de acceso de lo que nombra el token (los proyectos de la lista y, en un agente de organización,
// todas las que alcanza: orgs) y, con él, vuelve a comprobarlo: el token no puede nacer con algo de donde están sacando a la
// persona. Al rotar se copia la lista que el viejo tiene ahora, no la que se leyó antes. Sin lista, el token de un agente de
// organización lleva todos sus roles, así que quien lo emite o lo rota tiene que tener ya al menos lo mismo; con lista, en cada
// proyecto de ella. Y en los dos casos tiene que pasar lo que exige cada organización alcanzada. Devuelve los proyectos del
// token nuevo.
func (s *Service) stillAllowed(ctx context.Context, q *store.Queries, c accounts.Caller, owner store.User, projects []uuid.UUID, rotatedFrom *uuid.UUID, orgs []uuid.UUID) ([]uuid.UUID, error) {
	if err := accounts.LockAccess(ctx, q, orgs, projects, c.Actor.ID, owner.ID); err != nil {
		return nil, err
	}
	for _, id := range []uuid.UUID{c.Actor.ID, owner.ID} {
		if ok, err := accounts.Active(ctx, q, id); err != nil {
			return nil, err
		} else if !ok {
			return nil, refuse(accounts.KindForbidden, textos.CuentasTokensDesactivada)
		}
	}
	az := authz.New(q)
	res, act := authz.UserRes(owner.ID), authz.TokenManage
	if owner.Kind == "agent" {
		res, act = authz.AgentRes(owner), authz.AgentManage
	}
	if !az.Can(ctx, c.Actor, act, res) {
		return nil, refuse(accounts.KindForbidden, textos.CuentasTokensNoGestionas)
	}
	if rotatedFrom != nil {
		old, err := q.GetToken(ctx, *rotatedFrom)
		if err != nil {
			return nil, err
		}
		if old.RevokedAt.Valid {
			return nil, refuse(accounts.KindInvalid, textos.CuentasTokensCaducado)
		}
		if owner.ResponsibleOrgID == nil {
			return old.ProjectIds, nil
		}
		projects = old.ProjectIds // rotar entrega el secreto a quien rota: se comprueba como al emitir
	}
	if owner.ResponsibleOrgID != nil {
		// Los roles se leen con el cerrojo ya tomado. Con lista, el token no llega a los demás.
		var reach agentReach
		if len(projects) == 0 {
			var err error
			if reach, err = readReach(ctx, q, owner.ID); err != nil {
				return nil, err
			}
		}
		reached, err := orgsReached(ctx, q, *owner.ResponsibleOrgID, projects, reach)
		if err != nil {
			return nil, err
		}
		if err := admits(ctx, az, c.Actor, reached); err != nil {
			return nil, err
		}
		if err := reach.within(ctx, az, c.Actor); err != nil {
			return nil, err
		}
	}
	for _, id := range projects {
		p, err := q.GetProjectByID(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !az.Can(ctx, c.Actor, authz.ProjectRead, authz.ProjectRes(p)) {
			return nil, bad(textos.CuentasTokensProyectoSinAcceso)
		}
		if err != nil {
			return nil, err
		}
		if owner.ResponsibleOrgID == nil {
			continue // el agente de una persona no pasa del rol de ella
		}
		// Poder leerlo no basta: el token actúa con el rol del agente, que puede escribir donde quien lo pide solo mira.
		res := authz.ProjectRes(p)
		theirs, err := az.ProjectRole(ctx, authz.ActorOf(owner), res)
		if err != nil {
			return nil, err
		}
		mine, err := az.ProjectRole(ctx, c.Actor, res)
		if err != nil {
			return nil, err
		}
		covered, err := az.CoversCustom(ctx, c.Actor, owner.ID, res)
		if err != nil {
			return nil, err
		}
		if !mine.AtLeast(theirs) || !covered {
			return nil, refuse(accounts.KindForbidden, textos.CuentasTokensMasRol)
		}
	}
	return projects, nil
}

func normalizePerms(in []authz.Action) ([]string, error) {
	seen := map[authz.Action]bool{}
	var out []string
	for _, a := range in {
		if !authz.IsTokenGrantable(a) && !authz.IsPersonalOnly(a) && !authz.IsTokenMarked(a) {
			return nil, badWith(func(ctx context.Context) string { return textos.CuentasTokensPermisoNoVa.T(ctx, string(a)) })
		}
		if !seen[a] {
			seen[a] = true
			out = append(out, string(a))
		}
	}
	if len(out) == 0 {
		return nil, bad(textos.CuentasTokensEligePermiso)
	}
	sort.Strings(out)
	return out, nil
}

// ownPersonal niega, al emitir y al rotar, los permisos de authz.PersonalOnly a todo lo que no sea una persona creando su
// propio token: ni el de un agente, ni el que crea o rota la administración en nombre de otro (vería el secreto). Los de
// authz.TokenMarked los pone además en el token de un agente solo quien responde por él, con su sesión.
func ownPersonal(c accounts.Caller, owner store.User, perms []string) error {
	for _, p := range perms {
		if a := authz.Action(p); authz.IsTokenMarked(a) {
			theirs := c.Actor.ID == owner.ID // token propio
			if owner.Kind == "agent" {       // el de una organización: quien lo emite pasa a responder (authz.agentMarked)
				theirs = owner.ResponsibleUserID == nil || *owner.ResponsibleUserID == c.Actor.ID
			}
			if !theirs || !c.Actor.IsHuman() || c.Actor.Token != nil {
				return refuseWith(accounts.KindForbidden, func(ctx context.Context) string {
					return textos.CuentasTokensSoloResponsable.T(ctx, authz.ActionLabelIn(ctx, a))
				})
			}
		}
		if a := authz.Action(p); authz.IsPersonalOnly(a) && (owner.Kind == "agent" || c.Actor.ID != owner.ID || c.Actor.Token != nil) {
			return refuseWith(accounts.KindForbidden, func(ctx context.Context) string { return textos.CuentasTokensSoloPersonal.T(ctx, string(a)) })
		}
	}
	return nil
}

// Principal es lo que resulta de autenticar un token.
type Principal struct {
	Actor authz.Actor
	Token store.ApiToken
	// Audience es el recurso para el que se emitió (RFC 8707): vacío en un token personal o de agente, que vale en todos.
	Audience string
	// App es la aplicación autorizada de un token OAuth; cero en un token personal o de agente.
	App uuid.UUID
}

// Los recursos de un token OAuth. Un token emitido para uno no vale en el otro.
const (
	AudienceAPI = "api" // /api/v1 y el intercambio hacia jigd
	AudienceMCP = "mcp" // el servidor MCP, /mcp
)

// ScopeOf convierte la fila de un token en su alcance para authz.
func ScopeOf(t store.ApiToken) authz.TokenScope { return diferido.ScopeOf(t) }

// touchSkip queda por debajo del minuto de TouchToken, para que un desfase pequeño de relojes nunca deje un uso sin anotar.
const touchSkip = 50 * time.Second

// Authenticate valida un token para la API y el intercambio hacia jigd. No distingue entre desconocido, vencido, revocado,
// de cuenta desactivada o emitido para otro recurso.
func (s *Service) Authenticate(ctx context.Context, raw, ip string) (Principal, error) {
	return s.authenticateFor(ctx, raw, ip, AudienceMCP)
}

// AuthenticateMCP valida un token para el servidor MCP: un token personal o de agente, o uno OAuth emitido para /mcp.
func (s *Service) AuthenticateMCP(ctx context.Context, raw, ip string) (Principal, error) {
	return s.authenticateFor(ctx, raw, ip, AudienceAPI)
}

func (s *Service) authenticateFor(ctx context.Context, raw, ip, foreign string) (Principal, error) {
	pr, err := s.authenticate(ctx, raw, ip)
	if err == nil && pr.Audience == foreign {
		return Principal{}, ErrInvalidToken
	}
	return pr, err
}

func (s *Service) authenticate(ctx context.Context, raw, ip string) (Principal, error) {
	if strings.HasPrefix(raw, PrefixOAuthAccess) {
		if s.OAuth == nil || len(raw) > 200 {
			return Principal{}, ErrInvalidToken
		}
		pr, err := s.OAuth.Authenticate(ctx, raw, ip)
		if err == nil {
			authz.Identify(ctx, pr.Actor.ID)
			apiusage.Identify(ctx, apiusage.KindApp, pr.App, pr.Actor.ID)
		}
		return pr, err
	}
	if !strings.HasPrefix(raw, PrefixPerson) && !strings.HasPrefix(raw, PrefixAgent) || len(raw) > 200 {
		return Principal{}, ErrInvalidToken
	}
	row, err := s.q.GetTokenByHash(ctx, secret.Hash(raw))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Principal{}, ErrInvalidToken
		}
		return Principal{}, err
	}
	if row.OwnerDisabledAt.Valid {
		return Principal{}, ErrInvalidToken
	}
	tok := store.ApiToken{ID: row.ID, UserID: row.UserID, Name: row.Name, Prefix: row.Prefix, TokenHash: row.TokenHash, Permissions: row.Permissions,
		ProjectIds: row.ProjectIds, CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt, LastUsedAt: row.LastUsedAt, DeployEnvironments: row.DeployEnvironments}
	scope := ScopeOf(tok)
	if row.OwnerKind == "agent" {
		// Recordada: es la misma cuenta que miran después los permisos y el cupo.
		owner, err := recuerdo.Queries{Queries: s.q}.GetUser(ctx, row.UserID)
		if err != nil {
			return Principal{}, err
		}
		if owner.PausedAt.Valid {
			return Principal{}, ErrAgentPaused
		}
		if scope.Responsible = owner.ResponsibleUserID; scope.Responsible == nil {
			scope.Responsible = row.CreatedBy // el de una organización: responde quien lo emitió
		}
	}
	actor := authz.Actor{ID: row.UserID, Kind: row.OwnerKind, Handle: row.OwnerHandle, Admin: row.OwnerAdmin}.WithToken(scope)
	authz.Identify(ctx, actor.ID) // de quién es la petición, para las redes de cada organización (authz/redes.go)
	if ok, err := s.az.Usable(ctx, actor); err != nil {
		return Principal{}, err
	} else if !ok { // el agente de quien ya no está, o que ya no puede administrarlo
		return Principal{}, ErrInvalidToken
	}
	// TouchToken solo escribe si el último uso tiene más de un minuto, y la fila recién leída ya lo dice: no se pregunta en balde.
	if !row.LastUsedAt.Valid || time.Since(row.LastUsedAt.Time).Abs() >= touchSkip {
		_ = s.q.TouchToken(ctx, store.TouchTokenParams{ID: row.ID, LastUsedIp: &ip})
	}
	apiusage.Identify(ctx, apiusage.KindToken, tok.ID, actor.ID)
	return Principal{Actor: actor, Token: tok}, nil
}

// List devuelve los tokens vigentes de una cuenta (sin secretos).
func (s *Service) List(ctx context.Context, c accounts.Caller, owner store.User) ([]store.ApiToken, error) {
	if err := s.authorize(ctx, c, owner); err != nil {
		return nil, err
	}
	return s.q.ListTokensOfUser(ctx, owner.ID)
}

func (s *Service) load(ctx context.Context, c accounts.Caller, id uuid.UUID) (store.ApiToken, store.User, error) {
	tok, err := s.q.GetToken(ctx, id)
	if err != nil {
		return tok, store.User{}, refuse(accounts.KindNotFound, textos.CuentasTokensNoExiste)
	}
	owner, err := s.q.GetUser(ctx, tok.UserID)
	if err != nil {
		return tok, owner, err
	}
	if err := s.authorize(ctx, c, owner); err != nil {
		return tok, owner, refuse(accounts.KindNotFound, textos.CuentasTokensNoExiste)
	}
	return tok, owner, nil
}

// Revoke anula un token ya.
func (s *Service) Revoke(ctx context.Context, c accounts.Caller, id uuid.UUID) error {
	tok, owner, err := s.load(ctx, c, id)
	if err != nil {
		return err
	}
	by := c.Actor.ID
	n, err := s.q.RevokeToken(ctx, store.RevokeTokenParams{ID: tok.ID, UserID: owner.ID, RevokedBy: &by})
	if err != nil {
		return err
	}
	if n == 0 {
		return refuse(accounts.KindNotFound, textos.CuentasTokensYaRevocado)
	}
	return audit.Record(ctx, s.q, audit.Event{OrgID: owner.ResponsibleOrgID, Action: audit.TokenRevoked, ResourceKind: "token", ResourceID: tok.ID.String(), IP: c.IP,
		Detail: map[string]any{"titular": owner.Handle, "nombre": tok.Name}}.By(c.Actor))
}

// Rotate emite un token nuevo con el mismo alcance y la misma duración que el viejo, nunca mayor, y deja el viejo valiendo solo
// `grace` más (por defecto un día).
func (s *Service) Rotate(ctx context.Context, c accounts.Caller, id uuid.UUID, grace time.Duration) (string, store.ApiToken, error) {
	old, owner, err := s.load(ctx, c, id)
	if err != nil {
		return "", store.ApiToken{}, err
	}
	if old.RevokedAt.Valid || !old.ExpiresAt.Time.After(s.now()) {
		return "", store.ApiToken{}, refuse(accounts.KindInvalid, textos.CuentasTokensCaducado)
	}
	if grace <= 0 {
		grace = DefaultGrace
	}
	// Se redondea al minuto: created_at lo pone la base al abrir la transacción y el vencimiento se calcula un poco después;
	// sin redondear, cada rotación alargaría algo la vida.
	ttl := min(old.ExpiresAt.Time.Sub(old.CreatedAt.Time).Round(time.Minute), MaxTTL)
	// Rotar no puede dejar uno que la regla ya no deje usar: se acorta al tope de lo que alcanza.
	if most, err := s.dayCap(ctx, owner, old.ProjectIds); err != nil {
		return "", store.ApiToken{}, err
	} else if most > 0 {
		ttl = min(ttl, most)
	}
	return s.insert(ctx, c, owner, old.Name, old.Permissions, old.ProjectIds, old.DeployEnvironments, ttl, &old.ID, grace, audit.TokenRotated)
}
