// Package aparatos junta en una lista todo lo que puede actuar con una cuenta sin volver a entrar: las sesiones del navegador,
// las de `jh` y `jig`, las aplicaciones autorizadas y los tokens, de la persona y de los agentes de los que responde; y lo
// cierra (docs/CUENTAS-Y-PERMISOS.md, «Sesiones y aparatos»).
//
// Quién ve qué: una persona, lo suyo, lo de los agentes a su cargo y lo de los agentes de las organizaciones donde es dueña.
// Un agente, solo lo suyo. Para cerrar algo hay que verlo: no hay otra regla. Lo ajeno contesta igual que lo que no existe.
//
// Nunca sale el valor de una credencial, ni su huella ni su prefijo. Los ejecutores (runners) siguen en Ajustes → Máquinas.
//
// Las consultas van en contexto de mantenimiento: la cuenta y sus agentes cruzan organizaciones, y el filtro por persona es
// cada consulta.
package aparatos

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/terminalid"
	"jighub/internal/textos"
)

// Kind dice qué es cada cosa.
type Kind string

const (
	Web      Kind = "web"        // sesión del navegador
	Terminal Kind = "jh"         // sesión de jh aprobada en el navegador
	Machine  Kind = "jig"        // sesión de `jig login`
	App      Kind = "aplicacion" // aplicación de terceros o cliente MCP autorizado
	Token    Kind = "token"      // token de la API, personal o de agente
)

// Label es el nombre de la clase para leerlo.
func (k Kind) Label(ctx context.Context) string {
	switch k {
	case Web:
		return textos.CuentasConectarNavegador.T(ctx)
	case Terminal:
		return "Terminal (jh)" // idioma: no
	case Machine:
		return "jig"
	case App:
		return textos.CuentasConectarAplicacion.T(ctx)
	case Token:
		return textos.ComunToken.T(ctx)
	}
	return string(k)
}

// Item es algo que puede actuar con una cuenta. Las horas que no hay van a cero.
type Item struct {
	Kind       Kind
	ID         uuid.UUID
	Account    uuid.UUID
	Handle     string // de la cuenta con la que actúa
	Agent      bool
	Name       string // navegador y sistema, máquina, aplicación o nombre del token
	System     string // sistema de la máquina
	ApprovedBy string // quién la aprobó, si no es la misma cuenta
	Created    time.Time
	LastUsed   time.Time
	Expires    time.Time // en jh, jig y aplicaciones, cuándo se apaga si no se usa; ya pasada: ver Expired
	IP         string    // desde donde se abrió (solo el navegador lo guarda)
	LastIP     string    // desde donde se usó por última vez
	Current    bool      // es la credencial con la que se está pidiendo
	Replaced   bool      // token ya rotado: tiene sucesor y solo espera a apagarse
	Managed    bool      // su cuenta es la propia o la de un agente a cargo de quien mira
	OfOrg      bool      // su cuenta es la de un agente de una organización, que no entra en «cerrar todas las demás»
	Revoked    time.Time // cuándo se cerró (solo en Past)

	org *uuid.UUID // organización responsable del agente, para su auditoría
}

// Expired dice que ya no puede actuar aunque siga en la lista: una sesión de jh o jig, o una aplicación, que dejó de usarse.
func (i Item) Expired() bool { return !i.Expires.IsZero() && !i.Expires.After(time.Now()) }

const (
	pairingWindow = 10 * time.Minute    // recién aprobada, jig todavía no ha recogido su token
	idleLife      = 30 * 24 * time.Hour // lo que dura un token de refresco (oauthsrv.RefreshTTL)
)

// grantEnds es cuándo se apaga una autorización de jh, jig o aplicación si no se usa; until es lo que dura su último token sin
// revocar (cero: no queda ninguno). Cero: recién aprobada, todavía sin token.
func grantEnds(now, created, lastUsed, until time.Time) time.Time {
	switch {
	case until.After(now):
		return until
	case now.Sub(created) <= pairingWindow:
		return time.Time{}
	case !until.IsZero():
		return until
	}
	// Sus tokens vencidos ya se borraron.
	if lastUsed.IsZero() {
		lastUsed = created
	}
	if end := lastUsed.Add(idleLife); end.Before(now) {
		return end
	}
	return now
}

// GrantExpired es Item.Expired para las páginas que listan autorizaciones por su cuenta.
func GrantExpired(created, lastUsed, until time.Time) bool {
	return Item{Expires: grantEnds(time.Now(), created, lastUsed, until)}.Expired()
}

// Viewer es quien pide.
type Viewer struct {
	Actor       authz.Actor
	IP          string
	SessionHash []byte    // la sesión del navegador de esta petición
	TokenID     uuid.UUID // el token con el que se pide por la API
}

var (
	// ErrNotFound vale igual para lo que no existe, lo ya cerrado y lo ajeno.
	ErrNotFound = refusal(accounts.KindNotFound, textos.CuentasConectarNoExisteOCerrado)
	// ErrForbidden es quien no puede mirar sesiones con esa credencial.
	ErrForbidden = refusal(accounts.KindForbidden, textos.CuentasConectarTokenSinSesiones)
)

// translated es un *accounts.Error que la web enseña en el idioma de quien mira; errors.As sigue encontrando el
// *accounts.Error y su mensaje sigue en español.
type translated struct {
	err  *accounts.Error
	text idioma.Texto
}

func (e *translated) Error() string       { return e.err.Error() }
func (e *translated) Unwrap() error       { return e.err }
func (e *translated) Texto() idioma.Texto { return e.text }

func refusal(kind accounts.Kind, text idioma.Texto) error {
	return &translated{&accounts.Error{Kind: kind, Msg: text.En(idioma.ES)}, text}
}

// Service lista y cierra.
type Service struct {
	pool *pgxpool.Pool
	az   *authz.Authorizer
}

// New crea el servicio.
func New(pool *pgxpool.Pool, az *authz.Authorizer) *Service {
	return &Service{pool: pool, az: az}
}

// Allowed dice si ese actor puede mirar y cerrar lo suyo (y, si es persona, lo de sus agentes). El token de un agente siempre
// puede con lo suyo: cerrar no da poder. El de una persona necesita account.sessions, y uno limitado a unos proyectos no vale.
func Allowed(ctx context.Context, az *authz.Authorizer, actor authz.Actor) bool {
	if actor.IsAnonymous() || actor.Disabled {
		return false
	}
	if !actor.IsHuman() && (actor.Token == nil || actor.Token.PerProject == nil) {
		return true
	}
	return az.Can(ctx, actor, authz.AccountSessions, authz.UserRes(actor.ID))
}

type account struct {
	id     uuid.UUID
	handle string
	agent  bool
	org    *uuid.UUID
}

// accounts son las cuentas cuyas credenciales ve quien pide, la suya primero.
func (s *Service) accounts(ctx context.Context, v Viewer) ([]account, error) {
	mt := rls.Maintenance(ctx, "sesiones y aparatos: los agentes de una persona y de sus organizaciones") // idioma: no
	rows, err := s.pool.Query(mt, `SELECT u.id, u.handle, u.kind = 'agent', COALESCE(u.responsible_user_id = $1, false), u.responsible_org_id
		FROM users u
		WHERE u.id = $1 OR ($2 AND u.kind = 'agent' AND (u.responsible_user_id = $1
			OR u.responsible_org_id IN (SELECT m.org_id FROM org_members m WHERE m.user_id = $1 AND m.role = 'owner')))
		ORDER BY u.id <> $1, u.handle`, v.Actor.ID, v.Actor.IsHuman())
	if err != nil {
		return nil, err
	}
	type found struct {
		account
		mine bool
	}
	var all []found
	var f found
	if _, err := pgx.ForEachRow(rows, []any{&f.id, &f.handle, &f.agent, &f.mine, &f.org}, func() error {
		all = append(all, f)
		return nil
	}); err != nil {
		return nil, err
	}
	out := make([]account, 0, len(all))
	for _, x := range all {
		// Lo que llega por ser dueña de una organización se comprueba como cualquier otra cosa suya: lo que la organización exige
		// (dos pasos, SSO) y lo que el token alcanza.
		if x.id != v.Actor.ID && !x.mine {
			ok, err := s.ownsOrg(mt, v.Actor, x.org)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
		}
		out = append(out, x.account)
	}
	return out, nil
}

func (s *Service) ownsOrg(ctx context.Context, actor authz.Actor, org *uuid.UUID) (bool, error) {
	if org == nil {
		return false, nil
	}
	if t := actor.Token; t != nil {
		if t.DenyOrgs[*org] {
			return false, nil
		}
		shut, err := s.az.SSOShutsToken(ctx, actor, *org)
		if err != nil || shut {
			return false, err
		}
	}
	person := actor
	person.Token = nil
	role, err := s.az.OrgRole(ctx, person, *org)
	if err != nil {
		return false, err
	}
	return role.AtLeast(authz.RoleOwner), nil
}

// List es lo que ve quien pide: por cuenta (la suya primero), lo de ahora arriba, lo demás del uso más reciente al más viejo y
// lo caducado al final.
func (s *Service) List(ctx context.Context, v Viewer) ([]Item, error) {
	_, items, err := s.list(ctx, v)
	return items, err
}

func (s *Service) list(ctx context.Context, v Viewer) ([]account, []Item, error) {
	if !Allowed(ctx, s.az, v.Actor) {
		return nil, nil, ErrForbidden
	}
	accs, err := s.accounts(ctx, v)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]uuid.UUID, len(accs))
	byID := map[uuid.UUID]account{}
	order := map[uuid.UUID]int{}
	for i, a := range accs {
		ids[i], byID[a.id], order[a.id] = a.id, a, i
	}
	ctx = rls.Maintenance(ctx, "sesiones y aparatos de una cuenta y de sus agentes") // idioma: no
	var items []Item
	for _, read := range []func(context.Context, Viewer, []uuid.UUID) ([]Item, error){s.webSessions, s.grants, s.tokens} {
		got, err := read(ctx, v, ids)
		if err != nil {
			return nil, nil, err
		}
		items = append(items, got...)
	}
	for i := range items {
		if a, ok := byID[items[i].Account]; ok {
			items[i].Handle, items[i].Agent, items[i].org, items[i].Managed = a.handle, a.agent, a.org, true
			items[i].OfOrg = a.org != nil && a.id != v.Actor.ID
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if x, y := rank(order, a.Account), rank(order, b.Account); x != y {
			return x < y
		}
		if a.Handle != b.Handle {
			return a.Handle < b.Handle
		}
		if a.Current != b.Current {
			return a.Current
		}
		if x, y := a.Expired(), b.Expired(); x != y {
			return y
		}
		return seen(a).After(seen(b))
	})
	return accs, items, nil
}

// rank pone al final lo que no es de ninguna cuenta de la lista (una máquina que aprobó para un agente que ya no es suyo).
func rank(order map[uuid.UUID]int, id uuid.UUID) int {
	if i, ok := order[id]; ok {
		return i
	}
	return len(order)
}

func seen(i Item) time.Time {
	if i.LastUsed.IsZero() {
		return i.Created
	}
	return i.LastUsed
}

func (s *Service) webSessions(ctx context.Context, v Viewer, ids []uuid.UUID) ([]Item, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, user_id, device, user_agent, ip, last_ip, created_at, last_seen_at, expires_at,
			COALESCE(token_hash = $2, false)
		FROM sessions WHERE user_id = ANY($1) AND expires_at > now() AND last_seen_at > now() - interval '14 days'`, ids, v.SessionHash)
	if err != nil {
		return nil, err
	}
	var out []Item
	var (
		it                     Item
		agentString            string
		created, last, expires pgtype.Timestamptz
	)
	_, err = pgx.ForEachRow(rows, []any{&it.ID, &it.Account, &it.Name, &agentString, &it.IP, &it.LastIP, &created, &last, &expires, &it.Current}, func() error {
		x := it
		x.Kind, x.Created, x.LastUsed, x.Expires = Web, created.Time, last.Time, expires.Time
		if x.Name == "" { // sesiones anteriores a guardar el dispositivo
			x.Name = auth.ParseDevice(agentString).Label()
		}
		out = append(out, x)
		return nil
	})
	return out, err
}

// grants son lo autorizado y sin revocar: jh, jig y aplicaciones. Los ejecutores no.
func (s *Service) grants(ctx context.Context, v Viewer, ids []uuid.UUID) ([]Item, error) {
	approver := uuid.Nil
	if v.Actor.IsHuman() {
		approver = v.Actor.ID
	}
	rows, err := s.pool.Query(ctx, `SELECT g.id, g.user_id, u.handle, u.kind = 'agent', a.name, a.client_id, g.jkt <> '', g.machine, g.machine_os,
			COALESCE(ap.handle, ''), g.created_at, g.last_used_at, COALESCE(g.last_used_ip, ''),
			COALESCE(g.id = (SELECT t.grant_id FROM oauth_tokens t WHERE t.id = $3), false),
			(SELECT max(k.expires_at) FROM oauth_tokens k WHERE k.grant_id = g.id AND k.revoked_at IS NULL)
		FROM oauth_grants g
		JOIN oauth_apps a ON a.id = g.app_id
		JOIN users u ON u.id = g.user_id
		LEFT JOIN users ap ON ap.id = g.approved_by
		WHERE g.revoked_at IS NULL AND g.runner_id IS NULL AND (g.user_id = ANY($1) OR g.approved_by = $2)`, ids, approver, v.TokenID)
	if err != nil {
		return nil, err
	}
	var out []Item
	var (
		it                               Item
		app, client, machine, approvedBy string
		bound                            bool
		created, last, until             pgtype.Timestamptz
	)
	now := time.Now()
	_, err = pgx.ForEachRow(rows, []any{&it.ID, &it.Account, &it.Handle, &it.Agent, &app, &client, &bound, &machine, &it.System,
		&approvedBy, &created, &last, &it.LastIP, &it.Current, &until}, func() error {
		x := it
		x.Created, x.LastUsed = created.Time, last.Time
		x.Expires = grantEnds(now, x.Created, x.LastUsed, until.Time)
		switch {
		case client == terminalid.ClientID:
			x.Kind, x.Name = Terminal, machine
		case bound:
			x.Kind, x.Name = Machine, machine
		default:
			x.Kind, x.Name = App, app
		}
		if x.Name = strings.TrimSpace(x.Name); x.Name == "" {
			x.Name = app
		}
		if approvedBy != "" && approvedBy != x.Handle {
			x.ApprovedBy = approvedBy
		}
		out = append(out, x)
		return nil
	})
	return out, err
}

func (s *Service) tokens(ctx context.Context, v Viewer, ids []uuid.UUID) ([]Item, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, user_id, name, created_at, expires_at, last_used_at, COALESCE(last_used_ip, ''), id = $2,
			EXISTS (SELECT 1 FROM api_tokens n WHERE n.rotated_from = t.id AND n.revoked_at IS NULL)
		FROM api_tokens t WHERE user_id = ANY($1) AND revoked_at IS NULL AND expires_at > now()`, ids, v.TokenID)
	if err != nil {
		return nil, err
	}
	var out []Item
	var (
		it                     Item
		created, expires, last pgtype.Timestamptz
	)
	_, err = pgx.ForEachRow(rows, []any{&it.ID, &it.Account, &it.Name, &created, &expires, &last, &it.LastIP, &it.Current, &it.Replaced}, func() error {
		x := it
		x.Kind, x.Created, x.LastUsed, x.Expires = Token, created.Time, last.Time, expires.Time
		out = append(out, x)
		return nil
	})
	return out, err
}

// Close cierra una cosa de las que quien pide ve. Dice si era la credencial con la que lo pidió.
func (s *Service) Close(ctx context.Context, v Viewer, kind Kind, id uuid.UUID) (bool, error) {
	_, items, err := s.list(ctx, v)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(items, func(x Item) bool { return x.Kind == kind && x.ID == id })
	if i < 0 {
		return false, ErrNotFound
	}
	ctx = rls.Maintenance(ctx, "cerrar una sesión o credencial propia o de un agente a cargo") // idioma: no
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return closeItem(ctx, tx, v, items[i]) })
	if err != nil {
		return false, err
	}
	return items[i].Current, nil
}

// CloseAll cierra todo lo de una cuenta (vacía: la de quien pide) menos la credencial con la que se pide, y dice cuántas.
func (s *Service) CloseAll(ctx context.Context, v Viewer, handle string) (int, error) {
	accs, items, err := s.list(ctx, v)
	if err != nil {
		return 0, err
	}
	target := v.Actor.ID
	if handle = strings.TrimPrefix(strings.TrimSpace(handle), "@"); handle != "" {
		i := slices.IndexFunc(accs, func(a account) bool { return strings.EqualFold(a.handle, handle) })
		if i < 0 {
			return 0, refusal(accounts.KindNotFound, textos.CuentasConectarNingunaCuentaTuya)
		}
		target = accs[i].id
	}
	ctx = rls.Maintenance(ctx, "cerrar todo lo de una cuenta propia o de un agente a cargo") // idioma: no
	closed := 0
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		closed = 0
		for _, it := range items {
			if it.Account != target || it.Current {
				continue
			}
			err := closeItem(ctx, tx, v, it)
			if errors.Is(err, ErrNotFound) { // se cerró mientras tanto
				continue
			}
			if err != nil {
				return err
			}
			closed++
		}
		// Lo que estaba a medio conceder.
		if _, err := tx.Exec(ctx, `DELETE FROM oauth_codes WHERE user_id = $1`, target); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE device_codes SET state = 'denied' WHERE state = 'approved' AND decided_by = $1`, target)
		return err
	})
	if err != nil {
		return 0, err
	}
	return closed, nil
}

func closeItem(ctx context.Context, tx pgx.Tx, v Viewer, it Item) error {
	const reason = "cerrada desde Sesiones y aparatos" // idioma: no
	by := v.Actor.ID
	ev := audit.Event{OrgID: it.org, IP: v.IP, ResourceID: it.ID.String(), Detail: map[string]any{"nombre": it.Name, "cuenta": it.Handle}}
	var orgs []uuid.UUID
	switch it.Kind {
	case Web:
		tag, err := tx.Exec(ctx, `DELETE FROM sessions WHERE id = $1 AND user_id = $2`, it.ID, it.Account)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		ev.Action, ev.ResourceKind = audit.SessionRevoked, "session"
		ev.Detail = map[string]any{"dispositivo": it.Name, "ip_sesion": it.IP, "cuenta": it.Handle, "propia": it.Current}
	case Terminal, Machine, App:
		err := tx.QueryRow(ctx, `UPDATE oauth_grants SET revoked_at = now(), revoked_by = $2, revoked_reason = $3
			WHERE id = $1 AND revoked_at IS NULL AND runner_id IS NULL RETURNING org_ids`, it.ID, by, reason).Scan(&orgs)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE oauth_tokens SET revoked_at = now() WHERE grant_id = $1 AND revoked_at IS NULL`, it.ID); err != nil {
			return err
		}
		if it.Kind == App {
			ev.Action, ev.ResourceKind = audit.OAuthGrantRevoked, "oauth_grant"
		} else {
			ev.Action, ev.ResourceKind = audit.DeviceRevoked, "device"
			ev.Detail = map[string]any{"máquina": it.Name, "cuenta": it.Handle} // idioma: no
		}
	case Token:
		tag, err := tx.Exec(ctx, `UPDATE api_tokens SET revoked_at = now(), revoked_by = $3
			WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL`, it.ID, it.Account, by)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		ev.Action, ev.ResourceKind = audit.TokenRevoked, "token"
		ev.Detail = map[string]any{"titular": it.Handle, "nombre": it.Name}
	default:
		return ErrNotFound
	}
	q := store.New(tx)
	ev = ev.By(v.Actor)
	// Una autorización limitada a unas organizaciones deja una línea en la auditoría de cada una.
	if len(orgs) == 0 {
		return audit.Write(ctx, q, ev)
	}
	for _, id := range orgs {
		ev.OrgID = &id
		if err := audit.Write(ctx, q, ev); err != nil {
			return err
		}
	}
	return nil
}
