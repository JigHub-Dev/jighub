// Package tokens emite y valida los tokens de jighub: los tokens largos de grano fino de personas y agentes
// (`jh_pat_…`, `jh_agt_…`), el token corto JWT hacia jigd (RFC 9068, Ed25519), su JWKS, el intercambio RFC 8693 y la
// prueba de posesión DPoP (RFC 9449).
//
// Un token largo se muestra una sola vez al crearlo; en la base solo queda su SHA-256. Siempre vence (30 días por
// defecto, 90 como máximo) y solo puede lo que su titular puede y lo que su alcance declara (ver authz).
package tokens

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/secret"
	"jighub/internal/store"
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
var ErrInvalidToken = errors.New("token no válido")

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
		Detail: map[string]any{"acción": string(act)}}.By(c.Actor))
	return &accounts.Error{Kind: accounts.KindForbidden, Msg: "No tienes permiso para gestionar los tokens de esa cuenta."}
}

func bad(format string, a ...any) error {
	return &accounts.Error{Kind: accounts.KindInvalid, Msg: fmt.Sprintf(format, a...)}
}

// Create emite un token y devuelve su secreto (única vez que existe en claro).
func (s *Service) Create(ctx context.Context, c accounts.Caller, in CreateInput) (string, store.ApiToken, error) {
	if err := s.authorize(ctx, c, in.Owner); err != nil {
		return "", store.ApiToken{}, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 80 {
		return "", store.ApiToken{}, bad("Ponle un nombre al token (hasta 80 caracteres) para reconocerlo después.")
	}
	perms, err := normalizePerms(in.Permissions)
	if err != nil {
		return "", store.ApiToken{}, err
	}
	ttl := in.TTL
	if ttl == 0 {
		ttl = DefaultTTL
	}
	if ttl < time.Hour || ttl > MaxTTL {
		return "", store.ApiToken{}, bad("El vencimiento va de 1 hora a %d días.", int(MaxTTL.Hours()/24))
	}
	for _, id := range in.ProjectIDs {
		p, err := s.q.GetProjectByID(ctx, id)
		if err != nil || !s.az.Can(ctx, c.Actor, authz.ProjectRead, authz.ProjectRes(p)) {
			return "", store.ApiToken{}, bad("Uno de los proyectos elegidos no existe o no tienes acceso a él.")
		}
	}
	raw, tok, err := s.insert(ctx, c, in.Owner, name, perms, in.ProjectIDs, ttl, nil, audit.TokenCreated)
	return raw, tok, err
}

func (s *Service) insert(ctx context.Context, c accounts.Caller, owner store.User, name string, perms []string, projects []uuid.UUID, ttl time.Duration, rotatedFrom *uuid.UUID, action string) (string, store.ApiToken, error) {
	raw := secret.New(prefixFor(owner), secretLen)
	var tok store.ApiToken
	err := func() error {
		// Lo que el token de un agente de organización alcanza por sus roles, también fuera de ella. Antes de la transacción:
		// el alcance de filas de la petición escondería lo que quien emite no ve.
		var reach agentReach
		if owner.ResponsibleOrgID != nil {
			var err error
			all := rls.Maintenance(ctx, "token de un agente de organización: todo lo que alcanza")
			if reach.projects, err = s.q.ListProjectAccessOfUser(all, &owner.ID); err != nil {
				return err
			}
			if reach.orgs, err = s.q.ListOrgsForUser(all, owner.ID); err != nil {
				return err
			}
		}
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		q := store.New(tx)
		if projects, err = s.stillAllowed(ctx, q, c, owner, projects, rotatedFrom, reach); err != nil {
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
		}); err != nil {
			return err
		}
		if err := audit.Write(ctx, q, audit.Event{OrgID: owner.ResponsibleOrgID, Action: action, ResourceKind: "token", ResourceID: tok.ID.String(), IP: c.IP,
			Detail: map[string]any{"titular": owner.Handle, "nombre": name, "permisos": perms, "proyectos": len(projects), "vence": tok.ExpiresAt.Time.Format(time.RFC3339)}}.By(c.Actor)); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}()
	if err != nil {
		accounts.QuotaRejected(ctx, s.q, err, audit.Event{ResourceKind: "token", ResourceID: owner.Handle, IP: c.IP}.By(c.Actor))
		return "", store.ApiToken{}, err
	}
	return raw, tok, nil
}

// agentReach es lo que un agente de organización tiene por sus roles: en proyectos (directo o de equipo) y el de miembro en cada
// organización, que da los internos.
type agentReach struct {
	projects []store.ListProjectAccessOfUserRow
	orgs     []store.ListOrgsForUserRow
}

// within falla si el agente tiene en algún sitio más de lo que actor tiene ahí.
func (r agentReach) within(ctx context.Context, az *authz.Authorizer, actor authz.Actor) error {
	above := &accounts.Error{Kind: accounts.KindForbidden, Msg: "Ese agente llega a proyectos por encima de tu acceso: limita el token a proyectos donde tengas al menos su rol o pide que lo emita un dueño de la organización."}
	for _, g := range r.projects {
		mine, err := az.ProjectRole(ctx, actor, authz.Resource{Kind: authz.KindProject, ProjectID: g.ProjectID})
		if err != nil {
			return err
		}
		if !mine.AtLeast(authz.Role(g.Role)) {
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

// stillAllowed toma el cerrojo de acceso de lo que nombra el token (los proyectos de la lista y la organización de un agente
// suyo) y, con él, vuelve a comprobarlo: el token no puede nacer con algo de donde están sacando a la persona. Al rotar se copia
// la lista que el viejo tiene ahora, no la que se leyó antes. reach son los roles de un agente de organización: sin lista, el
// token los lleva todos, así que quien lo emite o lo rota tiene que tener ya al menos lo mismo; con lista, en cada proyecto de
// ella. Devuelve los proyectos del token nuevo.
func (s *Service) stillAllowed(ctx context.Context, q *store.Queries, c accounts.Caller, owner store.User, projects []uuid.UUID, rotatedFrom *uuid.UUID, reach agentReach) ([]uuid.UUID, error) {
	var orgs []uuid.UUID
	if owner.ResponsibleOrgID != nil {
		orgs = append(orgs, *owner.ResponsibleOrgID)
	}
	if err := accounts.LockAccess(ctx, q, orgs, projects, c.Actor.ID, owner.ID); err != nil {
		return nil, err
	}
	for _, id := range []uuid.UUID{c.Actor.ID, owner.ID} {
		if ok, err := accounts.Active(ctx, q, id); err != nil {
			return nil, err
		} else if !ok {
			return nil, &accounts.Error{Kind: accounts.KindForbidden, Msg: "Esa cuenta está desactivada."}
		}
	}
	az := authz.New(q)
	res, act := authz.UserRes(owner.ID), authz.TokenManage
	if owner.Kind == "agent" {
		res, act = authz.AgentRes(owner), authz.AgentManage
	}
	if !az.Can(ctx, c.Actor, act, res) {
		return nil, &accounts.Error{Kind: accounts.KindForbidden, Msg: "No tienes permiso para gestionar los tokens de esa cuenta."}
	}
	if rotatedFrom != nil {
		old, err := q.GetToken(ctx, *rotatedFrom)
		if err != nil {
			return nil, err
		}
		if old.RevokedAt.Valid {
			return nil, &accounts.Error{Kind: accounts.KindInvalid, Msg: "Ese token ya venció o se revocó: crea uno nuevo."}
		}
		if owner.ResponsibleOrgID == nil {
			return old.ProjectIds, nil
		}
		projects = old.ProjectIds // rotar entrega el secreto a quien rota: se comprueba como al emitir
	}
	if len(projects) == 0 {
		if err := reach.within(ctx, az, c.Actor); err != nil {
			return nil, err
		}
	}
	for _, id := range projects {
		p, err := q.GetProjectByID(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !az.Can(ctx, c.Actor, authz.ProjectRead, authz.ProjectRes(p)) {
			return nil, bad("Uno de los proyectos elegidos no existe o no tienes acceso a él.")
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
		if !mine.AtLeast(theirs) {
			return nil, &accounts.Error{Kind: accounts.KindForbidden, Msg: "En uno de los proyectos elegidos ese agente tiene más rol que tú: quítalo de la lista o pide que emita el token un dueño de la organización."}
		}
	}
	return projects, nil
}

func normalizePerms(in []authz.Action) ([]string, error) {
	seen := map[authz.Action]bool{}
	var out []string
	for _, a := range in {
		if !authz.IsTokenGrantable(a) {
			return nil, bad("El permiso «%s» no puede ir en un token.", a)
		}
		if !seen[a] {
			seen[a] = true
			out = append(out, string(a))
		}
	}
	if len(out) == 0 {
		return nil, bad("Elige al menos un permiso para el token.")
	}
	sort.Strings(out)
	return out, nil
}

// Principal es lo que resulta de autenticar un token.
type Principal struct {
	Actor authz.Actor
	Token store.ApiToken
	// Audience es el recurso para el que se emitió (RFC 8707): vacío en un token personal o de agente, que vale en todos.
	Audience string
}

// Los recursos de un token OAuth. Un token emitido para uno no vale en el otro.
const (
	AudienceAPI = "api" // /api/v1 y el intercambio hacia jigd
	AudienceMCP = "mcp" // el servidor MCP, /mcp
)

// ScopeOf convierte la fila de un token en su alcance para authz.
func ScopeOf(t store.ApiToken) authz.TokenScope {
	issuer := uuid.Nil
	if t.CreatedBy != nil {
		issuer = *t.CreatedBy
	}
	sc := authz.TokenScope{ID: t.ID, Permissions: map[authz.Action]bool{}, Issuer: &issuer}
	for _, p := range t.Permissions {
		sc.Permissions[authz.Action(p)] = true
	}
	if len(t.ProjectIds) > 0 {
		sc.ProjectIDs = map[uuid.UUID]bool{}
		for _, id := range t.ProjectIds {
			sc.ProjectIDs[id] = true
		}
	}
	return sc
}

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
		return s.OAuth.Authenticate(ctx, raw, ip)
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
		ProjectIds: row.ProjectIds, CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt, LastUsedAt: row.LastUsedAt}
	actor := authz.Actor{ID: row.UserID, Kind: row.OwnerKind, Handle: row.OwnerHandle, Admin: row.OwnerAdmin}.WithToken(ScopeOf(tok))
	if ok, err := s.az.Usable(ctx, actor); err != nil {
		return Principal{}, err
	} else if !ok { // el agente de quien ya no está, o que ya no puede administrarlo
		return Principal{}, ErrInvalidToken
	}
	_ = s.q.TouchToken(ctx, store.TouchTokenParams{ID: row.ID, LastUsedIp: &ip})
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
		return tok, store.User{}, &accounts.Error{Kind: accounts.KindNotFound, Msg: "Ese token no existe."}
	}
	owner, err := s.q.GetUser(ctx, tok.UserID)
	if err != nil {
		return tok, owner, err
	}
	if err := s.authorize(ctx, c, owner); err != nil {
		return tok, owner, &accounts.Error{Kind: accounts.KindNotFound, Msg: "Ese token no existe."}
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
		return &accounts.Error{Kind: accounts.KindNotFound, Msg: "Ese token ya estaba revocado."}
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
		return "", store.ApiToken{}, &accounts.Error{Kind: accounts.KindInvalid, Msg: "Ese token ya venció o se revocó: crea uno nuevo."}
	}
	if grace <= 0 {
		grace = DefaultGrace
	}
	// Se redondea al minuto: created_at lo pone la base al abrir la transacción y el vencimiento se calcula un poco después;
	// sin redondear, cada rotación alargaría algo la vida.
	ttl := min(old.ExpiresAt.Time.Sub(old.CreatedAt.Time).Round(time.Minute), MaxTTL)
	raw, tok, err := s.insert(ctx, c, owner, old.Name, old.Permissions, old.ProjectIds, ttl, &old.ID, audit.TokenRotated)
	if err != nil {
		return "", tok, err
	}
	if err := s.q.ShortenTokenExpiry(ctx, store.ShortenTokenExpiryParams{ID: old.ID, ExpiresAt: pgtype.Timestamptz{Time: s.now().Add(grace), Valid: true}}); err != nil {
		return "", tok, err
	}
	return raw, tok, nil
}
