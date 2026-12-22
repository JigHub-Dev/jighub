// Package accounts reúne las operaciones que cambian cuentas, organizaciones, equipos, agentes y accesos de proyecto.
//
// Cada operación recibe a quien la pide (Caller), decide con authz.Can, y escribe su registro de auditoría en la misma
// transacción que el cambio. Las rutas web y la API solo traducen peticiones a estas llamadas.
package accounts

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/avatar"
	"jighub/internal/db"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/scope"
	"jighub/internal/secret"
	"jighub/internal/store"
)

// Kind clasifica un error para que quien llama elija el código HTTP.
type Kind int

const (
	KindForbidden Kind = iota + 1
	KindInvalid
	KindConflict
	KindNotFound
	// KindQuota es una cuota agotada: el plan de la organización no deja sumar más. En HTTP es 402.
	KindQuota
	// KindRate es un tope por tiempo: hay que esperar, y Retry dice cuánto. En HTTP es 429 con Retry-After.
	KindRate
)

// Error es un error con mensaje para la persona.
type Error struct {
	Kind Kind
	Msg  string
	// Reason, en un nombre rechazado: HandleFormat, HandleReserved o HandleTaken.
	Reason string
	// Quota explica una cuota agotada (qué límite, cuánto se usa); solo en KindQuota.
	Quota *quota.Exceeded
	// Retry, en KindRate: cuánto falta para que vuelva a caber.
	Retry time.Duration
}

// HTTPStatus es el código HTTP que corresponde a un error de este paquete (500 si es de otra clase).
func HTTPStatus(err error) int {
	switch KindOf(err) {
	case KindForbidden:
		return 403
	case KindInvalid:
		return 400
	case KindConflict:
		return 409
	case KindNotFound:
		return 404
	case KindQuota:
		return 402
	case KindRate:
		return 429
	}
	return 500
}

func (e *Error) Error() string { return e.Msg }

// RetryIn es cuánto falta para que vuelva a caber (tope.RetryIn); 0 si el tope no se libera solo.
func (e *Error) RetryIn() time.Duration { return e.Retry }

func forbidden(msg string) error { return &Error{Kind: KindForbidden, Msg: msg} }
func invalid(format string, a ...any) error {
	return &Error{Kind: KindInvalid, Msg: fmt.Sprintf(format, a...)}
}
func conflict(format string, a ...any) error {
	return &Error{Kind: KindConflict, Msg: fmt.Sprintf(format, a...)}
}
func notFound(format string, a ...any) error {
	return &Error{Kind: KindNotFound, Msg: fmt.Sprintf(format, a...)}
}

// AsQuotaError convierte una cuota agotada de quota en el error de este paquete; cualquier otro error pasa igual.
func AsQuotaError(err error) error {
	var ex *quota.Exceeded
	if errors.As(err, &ex) {
		return &Error{Kind: KindQuota, Msg: ex.Error(), Quota: ex}
	}
	return err
}

// QuotaRejected deja en la auditoría un rechazo por cuota. Va aparte de la transacción que se deshizo: si no, el registro se
// perdería con ella. No hace nada si err no es de cuota. e lleva quién y desde dónde; se completan acción, organización y detalle.
func QuotaRejected(ctx context.Context, q store.Querier, err error, e audit.Event) {
	var ae *Error
	if !errors.As(err, &ae) || ae.Quota == nil {
		return
	}
	ex := ae.Quota
	e.Action, e.Result = audit.QuotaExceeded, audit.Denied
	e.OrgID = &ex.OrgID
	if ex.OrgID == uuid.Nil {
		e.OrgID = nil
	}
	if e.ResourceKind == "" {
		e.ResourceKind, e.ResourceID = "org", ex.OrgSlug
	}
	e.Detail = map[string]any{"recurso": string(ex.Resource), "límite": ex.Limit, "uso": ex.Used, "plan": ex.PlanKey, "ajuste_manual": ex.Manual}
	if ex.Subject != "" {
		e.Detail["cuenta"] = ex.Subject
	}
	audit.New(q).Log(ctx, e)
}

// JoinGate decide si hay plaza para quien acepta una invitación (quota.Service lo cumple).
type JoinGate interface {
	CheckJoin(ctx context.Context, q store.Querier, org uuid.UUID) error
}

// KindOf devuelve la clase de un error de este paquete (0 si es otro).
func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return 0
}

// Caller es quien pide una operación y desde dónde.
type Caller struct {
	Actor authz.Actor
	IP    string
}

// Service son las operaciones.
type Service struct {
	pool *pgxpool.Pool
	q    *store.Queries
	az   *authz.Authorizer
	au   *audit.Recorder
	now  func() time.Time
	// OpenOrgCreation deja que cualquier persona cree organizaciones (modo cloud). Si no, solo el administrador.
	OpenOrgCreation bool
	// FreeOrgs es cuántas organizaciones gratis puede crear cada persona además de su espacio personal (0: sin límite).
	FreeOrgs int
	// Sink recibe lo que de la visibilidad de un proyecto también vive en jig (si es público). nil: nadie más lo guarda.
	Sink VisibilitySink
	// OnDoubt avisa a la administración de que una fila quedó en duda (identidad.go). nil: queda solo en la auditoría.
	OnDoubt func(ctx context.Context, p store.Project, createdMs int64, taken bool)
	// AgentsPerPerson es cuántos agentes activos propios puede tener cada persona (0: sin tope; ver agentes_tope.go). Los de
	// una organización los limita su plan.
	AgentsPerPerson int
	// AgentsPerDay es cuántos agentes puede crear cada persona en 24 horas, propios y de organizaciones (0: sin tope).
	AgentsPerDay int
	// Quota aplica los límites del plan de cada organización (modo cloud). nil: nada se limita.
	Quota *quota.Service
	// Daily es el cupo diario de proyectos por persona. nil: sin cupo.
	Daily *DailyLimit
	// SSO son las dependencias del inicio de sesión único (sso.go). nil: el SSO no está disponible.
	SSO *SSODeps
	// EnterpriseAdminOnly (la nube): SSO y SCIM solo para la administración de la instalación (empresas.go). Contact es el
	// contacto público que se le da a quien no puede.
	EnterpriseAdminOnly bool
	Contact             string
	// RunnerRevoked avisa a jigd de un runner que se revocó al cortar un acceso (cortar.go). nil: no se avisa a nadie.
	RunnerRevoked func(ctx context.Context, runner uuid.UUID, reason string)
	// MaxAccounts es el tope de cuentas de la instalación (0: sin tope); lo aplica NewDirectoryAccount.
	MaxAccounts int
	// SignupsPerDay es el tope de altas por día (0: sin tope); también lo aplica NewDirectoryAccount.
	SignupsPerDay int
	// NewDirectoryAccount decide si el SCIM de una organización que no puso la administración puede crear otra cuenta
	// (auth.DirectoryAccount: modo de registro, tope, límite por IP y cupo diario). nil: no puede.
	NewDirectoryAccount func(ctx context.Context, q store.Querier, org uuid.UUID, by *uuid.UUID, ip string) error
}

// VisibilitySink aplica en jig la visibilidad de un proyecto: público en jighub es público en jig; interno y privado son
// privado en jig. jighub es el único sitio donde se decide; esto solo lo refleja. actor es quien lo pide (vacío: el servidor).
type VisibilitySink interface {
	SetPublic(ctx context.Context, actor, jigdProject string, public bool) error
}

// New crea el servicio.
func New(pool *pgxpool.Pool, az *authz.Authorizer) *Service {
	q := store.New(db.Joined{Pool: pool})
	return &Service{pool: pool, q: q, az: az, au: audit.New(q), now: time.Now}
}

var (
	handleRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,38}$`)
	teamRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,38}$`)
	projectRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,60}$`)
)

// Reserved son los nombres que no pueden ser una organización ni un usuario porque son rutas de jighub.
var Reserved = map[string]bool{
	"legal": true, "reportar": true,
	"static": true, "assets": true, "sso": true, "enlace": true, "entrar": true, "registro": true, "recuperar": true, "salir": true, "salud": true,
	"proyectos": true, "ajustes": true, "api": true, "orgs": true, "oauth": true, "invitacion": true, "admin": true, "mcp": true,
	"jighub": true, "well-known": true, "agentes": true, "equipos": true, "colecciones": true, "para-empezar": true, "buscar": true, "actividad": true, "insignias": true,
	"scim": true, "para-mirar": true, "avisos": true, "issues": true, "tableros": true, "nuevo": true, "importar": true,
	"importaciones": true, "moderacion": true, "migrar": true, "migraciones": true, "hooks": true, "dispositivo": true, "listo": true, "metrics": true, "sitemap": true, "paleta": true,
	"bienvenida": true, "ayuda": true, "avatar": true,
	// Lo sirve el proxy fuera de la aplicación (instalador de jig y, con jigd abierto, su API).
	"descargas": true,
	"v1":        true,
}

// ValidHandle comprueba el nombre de un usuario, agente u organización.
func ValidHandle(h string) error {
	if !handleRe.MatchString(h) {
		return &Error{Kind: KindInvalid, Reason: HandleFormat, Msg: "el nombre debe tener de 2 a 39 letras minúsculas, números o guiones, y empezar por letra o número"}
	}
	if Reserved[h] || strings.HasPrefix(h, DeletedHandlePrefix) {
		return &Error{Kind: KindInvalid, Reason: HandleReserved, Msg: fmt.Sprintf("«%s» está reservado", h)}
	}
	return nil
}

// tx corre fn en una transacción. Si org no es nil fija `jighub.org_id` para la Row Level Security del modo cloud.
func (s *Service) tx(ctx context.Context, org *uuid.UUID, fn func(q *store.Queries) error) error {
	return s.txIn(ctx, org, func(_ context.Context, q *store.Queries) error { return fn(q) })
}

// txIn es tx para cuando fn llama a quien consulta la base por su cuenta (permisos, frenos de altas): eso
// tiene que ir con el contexto que recibe fn, que lleva la transacción, y no pedir otra conexión (db.WithTx).
func (s *Service) txIn(ctx context.Context, org *uuid.UUID, fn func(ctx context.Context, q *store.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if org != nil {
		if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", org.String()); err != nil {
			return err
		}
	}
	in, end := db.WithTx(ctx, tx)
	defer end()
	if err := fn(in, store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

func (s *Service) denied(ctx context.Context, c Caller, org *uuid.UUID, act authz.Action, kind, id string) error {
	s.au.Log(ctx, audit.Event{OrgID: org, Action: audit.AccessDenied, ResourceKind: kind, ResourceID: id, Result: audit.Denied, IP: c.IP,
		Detail: map[string]any{"acción": string(act)}}.By(c.Actor))
	return forbidden("No tienes permiso para hacer esto.")
}

func (s *Service) must(ctx context.Context, c Caller, act authz.Action, res authz.Resource, org *uuid.UUID, kind, id string) error {
	if s.az.Can(ctx, c.Actor, act, res) {
		return nil
	}
	return s.denied(ctx, c, org, act, kind, id)
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// ---- organizaciones y miembros ----

// CreateOrg crea una organización, pública o privada, y deja a quien la crea como su dueño.
func (s *Service) CreateOrg(ctx context.Context, c Caller, slug, name string, private bool) (store.Organization, error) {
	slug, name = strings.ToLower(strings.TrimSpace(slug)), strings.TrimSpace(name)
	if !c.Actor.IsHuman() || !(c.Actor.Admin || s.OpenOrgCreation) {
		return store.Organization{}, s.denied(ctx, c, nil, "org.create", "org", slug)
	}
	if err := ValidHandle(slug); err != nil {
		return store.Organization{}, err
	}
	if name == "" {
		name = slug
	}
	if !c.Actor.Admin && Impersonates(name) {
		return store.Organization{}, impersonationError(name)
	}
	if err := CheckVisibleName(ctx, s.q, name, slug); err != nil {
		return store.Organization{}, err
	}
	return s.newOrg(ctx, c.Actor, c.IP, slug, name, private, false)
}

// newOrg da de alta una organización con su dueño, su plan y su rastro. personal es el espacio de una cuenta nueva: no
// cuenta para el límite.
func (s *Service) newOrg(ctx context.Context, actor authz.Actor, ip, slug, name string, private, personal bool) (store.Organization, error) {
	var org store.Organization
	err := s.tx(ctx, nil, func(q *store.Queries) (err error) {
		if !personal {
			if err = s.checkNewOrg(ctx, q, actor, slug); err != nil {
				return err
			}
		}
		if org, err = q.CreateOrg(ctx, store.CreateOrgParams{Slug: slug, Name: name, Private: private}); err != nil {
			return err
		}
		// La organización es nueva: nadie fijó su contexto todavía y sus filas (miembro, plan, auditoría) son de ella.
		if _, err = q.PinOrg(ctx, org.ID.String()); err != nil {
			return err
		}
		if err = q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: actor.ID, Role: string(authz.RoleOwner)}); err != nil {
			return err
		}
		if err = q.AddOrgOrigin(ctx, store.AddOrgOriginParams{OrganizationID: org.ID, CreatedBy: actor.ID, Personal: personal}); err != nil {
			return err
		}
		if _, err = q.SetOrgOnProfile(ctx, store.SetOrgOnProfileParams{OrgID: org.ID, UserID: actor.ID, OnProfile: true}); err != nil {
			return err
		}
		if s.Quota != nil {
			if err = s.Quota.Provision(ctx, q, org.ID); err != nil {
				return err
			}
		}
		visibility := "pública"
		if private {
			visibility = "privada"
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgCreated, ResourceKind: "org", ResourceID: slug, IP: ip,
			Detail: map[string]any{"visibilidad": visibility}}.By(actor))
	})
	if isUnique(err) {
		return store.Organization{}, conflict("Ya existe una organización llamada «%s».", slug)
	}
	return org, err
}

func (s *Service) userByHandle(ctx context.Context, handle string) (store.User, error) {
	u, err := s.q.GetUserByHandle(ctx, strings.ToLower(strings.TrimSpace(handle)))
	if errors.Is(err, pgx.ErrNoRows) || err == nil && u.DeletedAt.Valid { // una cuenta borrada no se encuentra ni se reactiva
		return store.User{}, notFound("No hay ninguna cuenta con el nombre «%s».", handle)
	}
	return u, err
}

// AddMember suma a una cuenta existente a la organización. En la nube, si no es quien lo pide, solo la invita: entra cuando
// lo acepta (invitaciones_nombre.go).
func (s *Service) AddMember(ctx context.Context, c Caller, org store.Organization, handle string, role authz.Role) error {
	if err := s.must(ctx, c, authz.OrgMembersManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if !role.Valid() {
		return invalid("Elige un rol.")
	}
	u, err := s.userByHandle(ctx, handle)
	if err != nil {
		return err
	}
	if u.Kind == "agent" && role == authz.RoleOwner {
		return invalid("Un agente no puede ser dueño de la organización.")
	}
	if u.DisabledAt.Valid {
		return invalid("Esa cuenta está desactivada.")
	}
	res := quota.Members
	if u.Kind == "agent" {
		res = quota.Agents
	}
	can := s.allowed(c, authz.OrgMembersManage, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	err = s.locked(ctx, org.ID, can, receivers(u), func(ctx context.Context, q *store.Queries) error {
		if err := stillEnabled(ctx, q, u.ID); err != nil {
			return err
		}
		if _, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID}); err == nil {
			return conflict("@%s ya es de la organización.", u.Handle)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := s.Quota.Check(ctx, q, org.ID, res, 1); err != nil {
			return AsQuotaError(err)
		}
		if ask, err := s.mustAccept(ctx, q, c, org.ID, u); err != nil {
			return err
		} else if ask { // nombrar dueña así es la misma propuesta: aceptar la invitación es consentir
			inv, _, err := s.invite(ctx, q, newInvite{org: org.ID, user: u, role: role, by: &c.Actor.ID, unlimited: c.Actor.Admin})
			if err != nil {
				return err
			}
			return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.InvitationCreated, ResourceKind: "invitation", ResourceID: inv.ID.String(), IP: c.IP,
				Detail: map[string]any{"usuario": u.Handle, "rol": role}}.By(c.Actor))
		}
		granted := role
		if offerOwner(c, u.ID, role) { // entra sin el cargo y lo acepta después
			granted = authz.RoleMaintainer
		}
		if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: string(granted)}); err != nil {
			return err
		}
		if granted != role {
			if err := q.OfferOrgOwnership(ctx, store.OfferOrgOwnershipParams{OrgID: org.ID, UserID: u.ID, OfferedBy: c.Actor.ID}); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.MemberAdded, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
			Detail: map[string]any{"rol": granted, "propuesto": role}}.By(c.Actor))
	})
	QuotaRejected(ctx, s.q, err, audit.Event{IP: c.IP}.By(c.Actor))
	return err
}

// SetMemberRole cambia el rol de un miembro. No deja a la organización sin dueño.
func (s *Service) SetMemberRole(ctx context.Context, c Caller, org store.Organization, userID uuid.UUID, role authz.Role) error {
	if err := s.must(ctx, c, authz.OrgMembersManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if !role.Valid() {
		return invalid("Elige un rol.")
	}
	can := s.allowed(c, authz.OrgMembersManage, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, []uuid.UUID{userID}, func(ctx context.Context, q *store.Queries) error {
		u, err := q.GetUser(ctx, userID)
		if err != nil {
			return notFound("Esa cuenta no existe.")
		}
		old, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: userID})
		if err != nil {
			return notFound("@%s no es de la organización.", u.Handle)
		}
		if u.Kind == "agent" && role == authz.RoleOwner {
			return invalid("Un agente no puede ser dueño de la organización.")
		}
		if old == string(authz.RoleOwner) && role != authz.RoleOwner {
			if n, err := q.CountOrgOwners(ctx, org.ID); err != nil {
				return err
			} else if n <= 1 {
				return conflict("La organización se quedaría sin dueño: propón a otro y espera a que lo acepte.")
			}
		}
		if old != string(authz.RoleOwner) && offerOwner(c, userID, role) {
			if err := q.OfferOrgOwnership(ctx, store.OfferOrgOwnershipParams{OrgID: org.ID, UserID: userID, OfferedBy: c.Actor.ID}); err != nil {
				return err
			}
			return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.MemberRole, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
				Detail: map[string]any{"antes": old, "después": old, "propuesto": role}}.By(c.Actor))
		}
		if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: userID, Role: string(role)}); err != nil {
			return err
		}
		if err := q.ClearOwnerOffer(ctx, store.ClearOwnerOfferParams{OrgID: org.ID, UserID: userID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.MemberRole, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
			Detail: map[string]any{"antes": old, "después": role}}.By(c.Actor))
	})
}

// RemoveMember saca a alguien de la organización: pierde ahí sus equipos, sus accesos directos y todo lo que tenían sus
// agentes, sus máquinas y los tokens que emitió (RevokeAccess).
func (s *Service) RemoveMember(ctx context.Context, c Caller, org store.Organization, userID uuid.UUID) error {
	selfLeave := c.Actor.ID == userID && c.Actor.IsHuman()
	if !selfLeave {
		if err := s.must(ctx, c, authz.OrgMembersManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
			return err
		}
	}
	const reason = "salió de la organización"
	var cut CutDone
	var can permit // irse no pide permiso
	if !selfLeave {
		can = s.allowed(c, authz.OrgMembersManage, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	}
	err := s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		u, err := q.GetUser(ctx, userID)
		if err != nil {
			return notFound("Esa cuenta no existe.")
		}
		old, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: userID})
		if err != nil {
			return notFound("@%s no es de la organización.", u.Handle)
		}
		if old == string(authz.RoleOwner) {
			if n, err := q.CountOrgOwners(ctx, org.ID); err != nil {
				return err
			} else if n <= 1 {
				return conflict("La organización se quedaría sin dueño: propón a otro y espera a que lo acepte.")
			}
		}
		by := c.Actor.ID
		if cut, err = expel(ctx, q, Cut{User: userID, By: &by, Org: &org.ID, Reason: reason}); err != nil {
			return err
		}
		if err := q.SetOrgLeftBySelf(ctx, store.SetOrgLeftBySelfParams{OrgID: org.ID, UserID: userID, Departed: selfLeave}); err != nil {
			return err
		}
		if err := noticeCut(ctx, q, org, u.Handle, selfLeave, old == string(authz.RoleOwner), cut); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.MemberRemoved, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
			Detail: cut.detail(map[string]any{"rol": old})}.By(c.Actor))
	})
	if err == nil {
		s.NotifyRevokedRunners(ctx, cut.Runners, reason)
	}
	return err
}

const invitationTTL = 7 * 24 * time.Hour

// CreateInvitation emite un enlace de un solo uso para sumar a alguien nuevo. Devuelve el secreto: solo existe ahora.
func (s *Service) CreateInvitation(ctx context.Context, c Caller, org store.Organization, role authz.Role, note string) (string, store.OrgInvitation, error) {
	if err := s.must(ctx, c, authz.OrgMembersManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return "", store.OrgInvitation{}, err
	}
	if !role.Valid() || role == authz.RoleOwner {
		return "", store.OrgInvitation{}, invalid("Una invitación da lector, contribuidor o mantenedor; el dueño se nombra después.")
	}
	token := secret.New("jh_inv_", 32)
	var inv store.OrgInvitation
	can := s.allowed(c, authz.OrgMembersManage, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	err := s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) (err error) {
		if err = s.Quota.Check(ctx, q, org.ID, quota.Members, 1); err != nil {
			return AsQuotaError(err)
		}
		by := c.Actor.ID
		if inv, err = q.CreateInvitation(ctx, store.CreateInvitationParams{
			OrgID: org.ID, Role: string(role), Note: strings.TrimSpace(note), TokenHash: secret.Hash(token), CreatedBy: &by, ExpiresAt: ts(s.now().Add(invitationTTL)),
		}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.InvitationCreated, ResourceKind: "invitation", ResourceID: inv.ID.String(), IP: c.IP,
			Detail: map[string]any{"rol": role}}.By(c.Actor))
	})
	QuotaRejected(ctx, s.q, err, audit.Event{IP: c.IP}.By(c.Actor))
	return token, inv, err
}

// RevokeInvitation anula una invitación pendiente.
func (s *Service) RevokeInvitation(ctx context.Context, c Caller, org store.Organization, id uuid.UUID) error {
	if err := s.must(ctx, c, authz.OrgMembersManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	can := s.allowed(c, authz.OrgMembersManage, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		n, err := q.RevokeInvitation(ctx, store.RevokeInvitationParams{ID: id, OrgID: org.ID})
		if err != nil {
			return err
		}
		if n == 0 {
			return notFound("Esa invitación ya no está pendiente.")
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.InvitationRevoked, ResourceKind: "invitation", ResourceID: id.String(), IP: c.IP}.By(c.Actor))
	})
}

// LookupInvitation devuelve la invitación vigente de un secreto y la organización a la que invita.
func (s *Service) LookupInvitation(ctx context.Context, token string) (store.OrgInvitation, store.Organization, error) {
	inv, err := s.q.GetInvitationByHash(ctx, secret.Hash(token))
	if err != nil {
		return inv, store.Organization{}, notFound("Esa invitación no existe, ya se usó o venció.")
	}
	org, err := s.q.GetOrg(ctx, inv.OrgID)
	return inv, org, err
}

// AcceptInvitation suma a quien la pide (una cuenta que ya entró) a la organización de la invitación.
func (s *Service) AcceptInvitation(ctx context.Context, c Caller, token string) (store.Organization, error) {
	if !c.Actor.IsHuman() {
		return store.Organization{}, s.denied(ctx, c, nil, "org.invitation.accept", "invitation", "")
	}
	inv, org, err := s.LookupInvitation(ctx, token)
	if err != nil {
		return org, err
	}
	u, err := s.q.GetUser(ctx, c.Actor.ID)
	if err != nil {
		return org, notFound("La cuenta no existe.")
	}
	err = s.tx(ctx, &org.ID, func(q *store.Queries) error {
		if cur, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID}); err == nil {
			return conflict("Ya eres de %s (con el rol %s).", org.Name, authz.Role(cur).Label())
		}
		return ConsumeInvitation(ctx, q, s.gate(), inv, u, c.IP)
	})
	QuotaRejected(ctx, s.q, err, audit.Event{IP: c.IP}.By(c.Actor))
	return org, err
}

// gate es la puerta de cuotas como JoinGate; nil si no hay cuotas.
func (s *Service) gate() JoinGate {
	if s.Quota == nil {
		return nil
	}
	return s.Quota
}

// ConsumeInvitation usa la invitación dentro de la transacción q: marca el uso y suma a la cuenta a la organización.
// gate (puede ser nil) comprueba la cuota de miembros del plan; si no hay plaza devuelve un error de clase KindQuota y no cambia nada.
func ConsumeInvitation(ctx context.Context, q *store.Queries, gate JoinGate, inv store.OrgInvitation, user store.User, ip string) error {
	// El cerrojo de la organización, el mismo que toma la baja SCIM: o la baja ya está y se ve, o esta entrada ya está y la baja
	// la quita.
	if _, err := q.LockOrgForQuota(ctx, inv.OrgID); err != nil {
		return err
	}
	// La baja por SCIM manda: un enlace que quedó sin usar no devuelve a quien el proveedor quitó.
	if off, err := q.ScimDeactivatedForJoin(ctx, store.ScimDeactivatedForJoinParams{OrgID: inv.OrgID, UserID: user.ID}); err != nil {
		return err
	} else if off {
		return forbidden("El proveedor de identidad de la organización dio de baja esta cuenta: la invitación no la devuelve. Tiene que reactivarla allí.")
	}
	if gate != nil {
		if err := gate.CheckJoin(ctx, q, inv.OrgID); err != nil {
			return AsQuotaError(err)
		}
	}
	n, err := q.UseInvitation(ctx, store.UseInvitationParams{ID: inv.ID, UsedBy: &user.ID})
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound("Esa invitación ya se usó o venció.")
	}
	if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: inv.OrgID, UserID: user.ID, Role: inv.Role}); err != nil {
		return err
	}
	return audit.Write(ctx, q, audit.Event{OrgID: &inv.OrgID, ActorID: user.ID, ActorKind: user.Kind, Action: audit.InvitationUsed,
		ResourceKind: "invitation", ResourceID: inv.ID.String(), IP: ip, Detail: map[string]any{"rol": inv.Role}})
}

// ---- equipos ----

// CreateTeam crea un equipo en la organización.
func (s *Service) CreateTeam(ctx context.Context, c Caller, org store.Organization, slug, name, desc string) (store.Team, error) {
	if err := s.must(ctx, c, authz.OrgTeamsManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return store.Team{}, err
	}
	slug, name = strings.ToLower(strings.TrimSpace(slug)), strings.TrimSpace(name)
	if !teamRe.MatchString(slug) {
		return store.Team{}, invalid("El nombre corto del equipo usa letras minúsculas, números y guiones (hasta 39).")
	}
	if name == "" {
		name = slug
	}
	if err := CheckVisibleName(ctx, s.q, name, org.Slug); err != nil {
		return store.Team{}, err
	}
	var t store.Team
	err := s.tx(ctx, &org.ID, func(q *store.Queries) (err error) {
		if t, err = q.CreateTeam(ctx, store.CreateTeamParams{OrgID: org.ID, Slug: slug, Name: name, Description: strings.TrimSpace(desc)}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamCreated, ResourceKind: "team", ResourceID: slug, IP: c.IP}.By(c.Actor))
	})
	if isUnique(err) {
		return store.Team{}, conflict("Ya hay un equipo «%s».", slug)
	}
	return t, err
}

// DeleteTeam borra un equipo (y con él los accesos que daba a proyectos).
func (s *Service) DeleteTeam(ctx context.Context, c Caller, org store.Organization, teamID uuid.UUID) error {
	if err := s.must(ctx, c, authz.OrgTeamsManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	can := s.allowed(c, authz.OrgTeamsManage, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		t, err := q.GetTeam(ctx, teamID)
		if err != nil || t.OrgID != org.ID {
			return notFound("Ese equipo no existe.")
		}
		if _, err := q.DeleteTeam(ctx, store.DeleteTeamParams{ID: teamID, OrgID: org.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamDeleted, ResourceKind: "team", ResourceID: t.Slug, IP: c.IP}.By(c.Actor))
	})
}

// errTeamAbove no nombra los proyectos: quien lo lee puede no verlos.
var errTeamAbove = forbidden("Ese equipo da acceso a proyectos por encima del tuyo y quien entra lo recibe: que lo añada quien ya lo tenga o un dueño de la organización.")

// teamWithinReach falla si el equipo da en algún proyecto más de lo que actor tiene ahí: si no, administrar equipos bastaría
// para darse, o dar, un acceso que solo decide quien es dueño del proyecto.
func teamWithinReach(ctx context.Context, q *store.Queries, actor authz.Actor, team uuid.UUID) error {
	roles, err := q.ListTeamProjectRoles(ctx, team)
	if err != nil {
		return err
	}
	az := authz.New(q)
	for _, r := range roles {
		mine, err := az.ProjectRole(ctx, actor, authz.Resource{Kind: authz.KindProject, ProjectID: r.ProjectID})
		if err != nil {
			return err
		}
		if !mine.AtLeast(authz.Role(r.Role)) {
			return errTeamAbove
		}
	}
	return nil
}

// AddTeamMember suma a un miembro de la organización a un equipo. Quien lo hace tiene que tener ya lo que el equipo da.
func (s *Service) AddTeamMember(ctx context.Context, c Caller, org store.Organization, teamID uuid.UUID, handle string) error {
	if err := s.must(ctx, c, authz.OrgTeamsManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	u, err := s.userByHandle(ctx, handle)
	if err != nil {
		return err
	}
	can := s.allowed(c, authz.OrgTeamsManage, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	err = s.locked(ctx, org.ID, can, receivers(u), func(ctx context.Context, q *store.Queries) error {
		t, err := q.GetTeam(ctx, teamID)
		if err != nil || t.OrgID != org.ID {
			return notFound("Ese equipo no existe.")
		}
		if _, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID}); err != nil {
			return invalid("@%s no es de la organización: súmalo primero como miembro.", u.Handle)
		}
		if err := stillEnabled(ctx, q, u.ID); err != nil {
			return err
		}
		if err := teamWithinReach(ctx, q, c.Actor, teamID); err != nil {
			return err
		}
		if err := q.AddTeamMember(ctx, store.AddTeamMemberParams{TeamID: teamID, OrgID: org.ID, UserID: u.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamMemberAdded, ResourceKind: "team", ResourceID: t.Slug, IP: c.IP,
			Detail: map[string]any{"usuario": u.Handle}}.By(c.Actor))
	})
	if errors.Is(err, errTeamAbove) {
		_ = s.denied(ctx, c, &org.ID, authz.ProjectAccess, "org", org.Slug) // solo el rastro: el motivo es el de errTeamAbove
	}
	return err
}

// RemoveTeamMember saca a alguien de un equipo.
func (s *Service) RemoveTeamMember(ctx context.Context, c Caller, org store.Organization, teamID, userID uuid.UUID) error {
	if err := s.must(ctx, c, authz.OrgTeamsManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	can := s.allowed(c, authz.OrgTeamsManage, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		t, err := q.GetTeam(ctx, teamID)
		if err != nil || t.OrgID != org.ID {
			return notFound("Ese equipo no existe.")
		}
		if n, err := q.RemoveTeamMember(ctx, store.RemoveTeamMemberParams{TeamID: teamID, UserID: userID}); err != nil {
			return err
		} else if n == 0 {
			return notFound("Esa persona no estaba en el equipo.")
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamMemberRemoved, ResourceKind: "team", ResourceID: t.Slug, IP: c.IP,
			Detail: map[string]any{"usuario_id": userID}}.By(c.Actor))
	})
}

// ---- proyectos: registro, visibilidad y acceso ----

// RegisterOnlyAdmin es la respuesta a quien quiere registrar un proyecto de jig sin ser de la administración.
const RegisterOnlyAdmin = "Solo el administrador de la instalación registra proyectos de jig."

// CreateProject registra en la organización un proyecto que ya existe en jigd; quien lo registra queda como su dueño. Solo la
// administración de la instalación: quien registra un nombre lee su código, así que ser dueño de una organización (hasta la
// personal) no basta. Los proyectos nuevos, importados y derivados no pasan por aquí: esos los escribe jig o los rechaza.
func (s *Service) CreateProject(ctx context.Context, c Caller, org store.Organization, slug, name, desc, jigdProject, visibility string) (store.Project, error) {
	if err := s.must(ctx, c, authz.OrgProjectCreate, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return store.Project{}, err
	}
	if !c.Actor.Admin {
		s.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: audit.AccessDenied, ResourceKind: "org", ResourceID: org.Slug, Result: audit.Denied, IP: c.IP,
			Detail: map[string]any{"acción": "registrar un proyecto de jig"}}.By(c.Actor))
		return store.Project{}, forbidden(RegisterOnlyAdmin)
	}
	if authz.DiskFull() {
		return store.Project{}, forbidden(authz.DiskFullMessage)
	}
	slug, name, jigdProject = strings.ToLower(strings.TrimSpace(slug)), strings.TrimSpace(name), strings.TrimSpace(jigdProject)
	if !projectRe.MatchString(slug) {
		return store.Project{}, invalid("El nombre corto del proyecto usa letras minúsculas, números, punto, guion y guion bajo.")
	}
	if jigdProject == "" {
		jigdProject = slug
	}
	if !scope.ValidProject(jigdProject) { // jig no lo admitiría y su cierre se reintentaría sin fin
		return store.Project{}, invalid("El nombre del proyecto en jig usa letras, números, punto, guion y guion bajo, sin empezar por punto.")
	}
	if name == "" {
		name = slug
	}
	if err := CheckVisibleName(ctx, s.q, name, org.Slug); err != nil {
		return store.Project{}, err
	}
	if err := checkVisibility(visibility); err != nil {
		return store.Project{}, err
	}
	var p store.Project
	ref := uuid.New() // la plaza del cupo diario
	// Antes de abrir la transacción: Spend usa la suya, y pedir otra conexión con una abierta cuelga todo con el pool lleno.
	if err := s.Daily.Spend(ctx, c.Actor.ID, ref); err != nil {
		return store.Project{}, err
	}
	can := s.allowed(c, authz.OrgProjectCreate, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	err := s.locked(ctx, org.ID, can, []uuid.UUID{c.Actor.ID}, func(ctx context.Context, q *store.Queries) (err error) {
		// Con el cerrojo, la organización no puede hacerse privada hasta el commit; se relee porque la que llega puede ser de antes.
		if visibility == authz.VisPublic {
			fresh, err := q.GetOrg(ctx, org.ID)
			if err != nil {
				return err
			}
			if err = CheckOrgAllows(fresh, visibility); err != nil {
				return err
			}
		}
		if err = s.Quota.Check(ctx, q, org.ID, quota.Projects, 1); err != nil {
			return AsQuotaError(err)
		}
		by := c.Actor.ID
		if p, err = q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: slug, Name: name, Description: strings.TrimSpace(desc), JigdProject: jigdProject, Visibility: visibility, CreatedBy: &by}); err != nil {
			return err
		}
		if c.Actor.IsHuman() {
			if err = q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &by, Role: string(authz.RoleOwner), CreatedBy: &by}); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.ProjectCreated, ResourceKind: "project", ResourceID: org.Slug + "/" + slug, IP: c.IP,
			Detail: map[string]any{"visibilidad": visibility}}.By(c.Actor))
	})
	if err != nil {
		_ = s.Daily.Refund(ctx, ref) // no se registró nada
	}
	if isUnique(err) {
		return store.Project{}, conflict("Ya hay un proyecto «%s» (o ese proyecto de jig ya está registrado).", slug)
	}
	QuotaRejected(ctx, s.q, err, audit.Event{IP: c.IP}.By(c.Actor))
	if err == nil {
		s.recordNew(context.WithoutCancel(ctx), jigdProject) // qué proyecto de jig se acaba de registrar
	}
	if err == nil && visibility == authz.VisPublic {
		if _, err := s.ApplyVisibility(context.WithoutCancel(ctx), c.Actor.Handle, jigdProject); err != nil {
			s.withdraw(ctx, c, p, authz.VisPrivate)
			return store.Project{}, invalid("El proyecto quedó registrado como privado: jig no aceptó hacerlo público (%v).", err)
		}
	} else if err == nil {
		s.ConfirmClosed(ctx, jigdProject)
	}
	return p, err
}

func checkVisibility(v string) error {
	switch v {
	case authz.VisPrivate, authz.VisInternal, authz.VisPublic:
		return nil
	}
	return invalid("La visibilidad es private, internal o public.")
}

// errAboveOrigin lo dice la base (jighub_tope_de_copia): la regla vive allí.
var errAboveOrigin = invalid("Una copia no puede ser más visible que su original.")

// SetVisibility cambia quién puede ver el proyecto. Sus copias nunca quedan por encima de él (docs/DECISIONES.md «Copias y
// visibilidad»). El orden con jig está en visibilidad.go.
func (s *Service) SetVisibility(ctx context.Context, c Caller, p store.Project, visibility string) (store.Project, error) {
	var hung bool
	return s.setVisibility(ctx, c, p, visibility, &hung)
}

// setVisibility es SetVisibility para quien cierra varios seguidos: con jigHung no se llama a jig para cerrar (ya quedó apuntado
// en la base y se reintenta solo), y se enciende cuando jig tarda en fallar.
func (s *Service) setVisibility(ctx context.Context, c Caller, p store.Project, visibility string, jigHung *bool) (store.Project, error) {
	if err := s.must(ctx, c, authz.ProjectVisibility, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return p, err
	}
	if err := checkVisibility(visibility); err != nil {
		return p, err
	}
	// Las copias públicas bajan con su original (lo hace la base): se apuntan antes, para anotarlo en sus organizaciones.
	var copies []store.ListPublicCopiesRow
	if visibility != authz.VisPublic {
		var err error
		if copies, err = s.q.ListPublicCopies(rls.Maintenance(ctx, "visibilidad: las copias públicas que bajan con su original"), p.ID); err != nil {
			return p, err
		}
	}
	var out store.Project
	var before string // la de ahora, con la fila bloqueada: la de `p` puede ser vieja
	err := s.tx(ctx, &p.OrgID, func(q *store.Queries) (err error) {
		if visibility == authz.VisPublic {
			if _, err := q.LockOrgForQuota(ctx, p.OrgID); err != nil {
				return err
			}
			org, err := q.GetOrg(ctx, p.OrgID)
			if err != nil {
				return err
			}
			if err = CheckOrgAllows(org, visibility); err != nil {
				return err
			}
		}
		cur, err := q.LockProjectVisibility(ctx, p.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("Ese proyecto ya no existe.")
		}
		if err != nil {
			return err
		}
		if cur.JigdDoubtMs != nil && visibility != authz.VisPrivate { // en duda no se abre (identidad.go)
			return errInDoubt
		}
		before = cur.Visibility
		if visibility != authz.VisPrivate { // lo que ocultó la moderación no se reabre (moderacion_acciones.go)
			held, err := q.ModerationHoldsProject(ctx, p.ID)
			if err != nil {
				return err
			}
			if held {
				return errModerationHidden
			}
		}
		if out, err = q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: visibility}); err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) && pe.ConstraintName == "jighub_tope_de_copia" {
				return errAboveOrigin
			}
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectVisibility, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"antes": before, "después": visibility}}.By(c.Actor))
	})
	if err != nil {
		return p, err
	}
	switch {
	case before == authz.VisPublic && visibility != authz.VisPublic:
		if !*jigHung {
			*jigHung = s.closeInJig(context.WithoutCancel(ctx), c.Actor.Handle, p.ID, out.JigdProject)
		}
		s.auditCopies(context.WithoutCancel(ctx), copies, visibility)
	case before != authz.VisPublic && visibility == authz.VisPublic:
		public, err := s.ApplyVisibility(context.WithoutCancel(ctx), c.Actor.Handle, out.JigdProject)
		if err != nil {
			s.withdraw(ctx, c, out, before)
			if isInDoubt(err) {
				return p, errInDoubt
			}
			return p, invalid("jig no aceptó el cambio de visibilidad (%v): no se cambió nada.", err)
		}
		if !public { // lo pudieron cerrar mientras jig contestaba: se devuelve lo que hay
			if cur, err := s.q.GetProjectByID(context.WithoutCancel(ctx), p.ID); err == nil {
				out = cur
			}
		}
	case before == authz.VisInternal && visibility == authz.VisPrivate:
		if !*jigHung {
			*jigHung = s.confirmClosed(ctx, out.JigdProject)
		}
	}
	return out, nil
}

// UpdateProject cambia el nombre y la descripción.
func (s *Service) UpdateProject(ctx context.Context, c Caller, p store.Project, name, desc string) (store.Project, error) {
	if err := s.must(ctx, c, authz.ProjectSettings, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return p, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return p, invalid("El proyecto necesita un nombre.")
	}
	if name != p.Name {
		if err := CheckVisibleName(ctx, s.q, name); err != nil {
			return p, err
		}
	}
	var out store.Project
	err := s.tx(ctx, &p.OrgID, func(q *store.Queries) (err error) {
		if out, err = q.UpdateProjectInfo(ctx, store.UpdateProjectInfoParams{ID: p.ID, Name: name, Description: strings.TrimSpace(desc)}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectUpdated, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP}.By(c.Actor))
	})
	return out, err
}

// SetProjectUserRole da (o cambia) el rol de una cuenta en un proyecto. Un agente nunca es dueño del proyecto. En la nube, a
// quien no es de la organización ni tiene ya un acceso a su nombre se le invita.
func (s *Service) SetProjectUserRole(ctx context.Context, c Caller, p store.Project, handle string, role authz.Role) error {
	if !role.Valid() {
		return invalid("Elige un rol.")
	}
	u, err := s.userByHandle(ctx, handle)
	// Sin el permiso sobre el proyecto solo se puede dar algo al agente propio: lo demás se niega igual exista o no el nombre.
	if !s.az.Can(ctx, c.Actor, authz.ProjectAccess, authz.ProjectRes(p)) && (err != nil || !s.az.CanGrant(ctx, c.Actor, p, u, role)) {
		return s.denied(ctx, c, &p.OrgID, authz.ProjectAccess, "project", p.Slug)
	}
	if err != nil {
		return err
	}
	if u.Kind == "agent" && role == authz.RoleOwner {
		return invalid("Un agente no puede ser dueño de un proyecto.")
	}
	if u.DisabledAt.Valid {
		return invalid("Esa cuenta está desactivada.")
	}
	can := permit{
		actor: c.Actor.ID,
		may:   func(ctx context.Context, az *authz.Authorizer) bool { return az.CanGrant(ctx, c.Actor, p, u, role) },
		deny: func(ctx context.Context) error {
			return s.denied(ctx, c, &p.OrgID, authz.ProjectAccess, "project", p.Slug)
		},
	}
	return s.locked(ctx, p.OrgID, can, receivers(u), func(ctx context.Context, q *store.Queries) error {
		if err := stillEnabled(ctx, q, u.ID); err != nil {
			return err
		}
		by := c.Actor.ID
		if ask, err := s.mustAcceptProject(ctx, q, c, p, u); err != nil {
			return err
		} else if ask {
			inv, _, err := s.invite(ctx, q, newInvite{org: p.OrgID, project: &p.ID, user: u, role: role, by: &by, unlimited: c.Actor.Admin})
			if err != nil {
				return err
			}
			return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.InvitationCreated, ResourceKind: "invitation", ResourceID: inv.ID.String(), IP: c.IP,
				Detail: map[string]any{"usuario": u.Handle, "rol": role, "proyecto": p.Slug}}.By(c.Actor))
		}
		if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: p.OrgID, ProjectID: p.ID, UserID: &u.ID, Role: string(role), CreatedBy: &by}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectRoleSet, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"usuario": u.Handle, "rol": role}}.By(c.Actor))
	})
}

// SetProjectTeamRole da (o cambia) el rol de un equipo en un proyecto.
func (s *Service) SetProjectTeamRole(ctx context.Context, c Caller, p store.Project, teamID uuid.UUID, role authz.Role) error {
	if err := s.must(ctx, c, authz.ProjectAccess, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return err
	}
	if !role.Valid() {
		return invalid("Elige un rol.")
	}
	can := s.allowed(c, authz.ProjectAccess, authz.ProjectRes(p), p.OrgID, "project", p.Slug)
	return s.locked(ctx, p.OrgID, can, nil, func(ctx context.Context, q *store.Queries) error {
		t, err := q.GetTeam(ctx, teamID)
		if err != nil || t.OrgID != p.OrgID {
			return notFound("Ese equipo no es de la organización del proyecto.")
		}
		by := c.Actor.ID
		if err := q.SetProjectTeamRole(ctx, store.SetProjectTeamRoleParams{OrgID: p.OrgID, ProjectID: p.ID, TeamID: &teamID, Role: string(role), CreatedBy: &by}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectRoleSet, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"equipo": t.Slug, "rol": role}}.By(c.Actor))
	})
}

// LeaveProject quita a quien lo pide los accesos que tiene a su nombre en un proyecto: a cualquiera lo pueden meter sin que
// acepte y tiene que poder salir. Lo que le llega por un equipo o por la organización se deja saliendo de ella.
func (s *Service) LeaveProject(ctx context.Context, c Caller, p store.Project) error {
	if !c.Actor.IsHuman() || c.Actor.Token != nil {
		return s.denied(ctx, c, &p.OrgID, authz.ProjectAccess, "project", p.Slug)
	}
	can := permit{} // quitarse lo propio
	return s.locked(ctx, p.OrgID, can, nil, func(ctx context.Context, q *store.Queries) error {
		if n, err := q.DeleteDirectProjectRoles(ctx, store.DeleteDirectProjectRolesParams{Project: p.ID, Member: c.Actor.ID}); err != nil {
			return err
		} else if n == 0 {
			return notFound("No tienes un acceso a tu nombre en este proyecto.")
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectRoleGone, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"salida": true}}.By(c.Actor))
	})
}

// RemoveProjectRole quita un acceso (de una persona, un agente o un equipo). Un proyecto no se queda sin dueño:
// el dueño de la organización siempre puede entrar y arreglarlo.
func (s *Service) RemoveProjectRole(ctx context.Context, c Caller, p store.Project, roleID uuid.UUID) error {
	if err := s.must(ctx, c, authz.ProjectAccess, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return err
	}
	can := s.allowed(c, authz.ProjectAccess, authz.ProjectRes(p), p.OrgID, "project", p.Slug)
	return s.locked(ctx, p.OrgID, can, nil, func(ctx context.Context, q *store.Queries) error {
		if n, err := q.DeleteProjectRole(ctx, store.DeleteProjectRoleParams{ID: roleID, ProjectID: p.ID}); err != nil {
			return err
		} else if n == 0 {
			return notFound("Ese acceso ya no existe.")
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectRoleGone, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"acceso_id": roleID}}.By(c.Actor))
	})
}

// ---- agentes ----

// AgentInput son los datos para crear un agente.
type AgentInput struct {
	Handle      string
	DisplayName string
	Bio         string
	// Org no nil: el responsable es la organización y el agente entra a ella con OrgRole (por defecto contributor).
	// Nil: el responsable es quien lo crea.
	Org     *store.Organization
	OrgRole authz.Role
}

// CreateAgent crea la cuenta de un agente, siempre colgada de un responsable.
func (s *Service) CreateAgent(ctx context.Context, c Caller, in AgentInput) (store.User, error) {
	in.Handle = strings.ToLower(strings.TrimSpace(in.Handle))
	if err := CheckAgentHandle(in.Handle); err != nil {
		return store.User{}, err
	}
	if in.DisplayName = strings.TrimSpace(in.DisplayName); in.DisplayName == "" {
		in.DisplayName = in.Handle
	}
	if !c.Actor.Admin {
		for _, name := range []string{in.Handle, in.DisplayName} {
			if Impersonates(name) {
				return store.User{}, impersonationError(name)
			}
		}
	}
	if taken, err := s.q.HandleLookalikeExists(ctx, Skeleton(in.Handle)); err != nil {
		return store.User{}, err
	} else if taken {
		return store.User{}, conflict("«%s» ya está en uso o se parece demasiado a un nombre que ya existe. Elige otro.", in.Handle)
	}
	if err := CheckVisibleName(ctx, s.q, in.DisplayName, in.Handle); err != nil {
		return store.User{}, err
	}
	var orgID *uuid.UUID
	if in.Org != nil {
		if err := s.must(ctx, c, authz.OrgAgentCreate, authz.OrgRes(in.Org.ID), &in.Org.ID, "org", in.Org.Slug); err != nil {
			return store.User{}, err
		}
		orgID = &in.Org.ID
		if in.OrgRole == "" {
			in.OrgRole = authz.RoleContributor
		}
		if !in.OrgRole.Valid() || in.OrgRole == authz.RoleOwner {
			return store.User{}, invalid("Un agente entra a la organización como lector, contribuidor o mantenedor.")
		}
	} else if err := s.must(ctx, c, authz.AgentCreate, authz.UserRes(c.Actor.ID), nil, "user", c.Actor.Handle); err != nil {
		return store.User{}, err
	}
	var agent store.User
	create := func(ctx context.Context, q *store.Queries) (err error) {
		// Antes que los topes de activos: con el del día gastado, desactivar un agente no sirve de nada.
		if err = s.agentDaily(ctx, q, c); err != nil {
			return err
		}
		if in.Org != nil {
			if err = s.Quota.Check(ctx, q, in.Org.ID, quota.Agents, 1); err != nil {
				return AsQuotaError(err)
			}
		} else if err = s.agentRoom(ctx, q, c, c.Actor.ID, uuid.Nil); err != nil {
			return err
		}
		by := c.Actor.ID
		params := store.CreateAgentParams{Handle: in.Handle, DisplayName: in.DisplayName, Bio: strings.TrimSpace(in.Bio), CreatedBy: &by}
		if in.Org != nil {
			params.ResponsibleOrgID = &in.Org.ID
		} else {
			params.ResponsibleUserID = &by
		}
		if agent, err = q.CreateAgent(ctx, params); err != nil {
			return err
		}
		if in.Org != nil {
			if err = q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: in.Org.ID, UserID: agent.ID, Role: string(in.OrgRole)}); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, audit.Event{OrgID: orgID, Action: audit.AgentCreated, ResourceKind: "agent", ResourceID: agent.Handle, IP: c.IP,
			Detail: map[string]any{"responsable_org": in.Org != nil}}.By(c.Actor))
	}
	var err error
	if in.Org != nil {
		can := s.allowed(c, authz.OrgAgentCreate, authz.OrgRes(in.Org.ID), in.Org.ID, "org", in.Org.Slug)
		err = s.locked(ctx, in.Org.ID, can, nil, create)
	} else {
		err = s.txIn(ctx, orgID, create)
	}
	if isUnique(err) {
		return store.User{}, conflict("Ya existe una cuenta llamada «%s».", in.Handle)
	}
	QuotaRejected(ctx, s.q, err, audit.Event{IP: c.IP}.By(c.Actor))
	return agent, err
}

// ProfileInput son los datos de perfil que escribe una persona (o el responsable, para su agente).
type ProfileInput struct {
	DisplayName, Bio, Company, Location string
}

// UpdateAgent cambia el perfil de un agente. Lo hace su responsable.
func (s *Service) UpdateAgent(ctx context.Context, c Caller, agent store.User, in ProfileInput) (store.User, error) {
	if err := s.mustAgent(ctx, c, agent); err != nil {
		return agent, err
	}
	return s.updateProfile(ctx, c, agent, in)
}

// UpdateOwnProfile cambia el perfil de quien lo pide.
func (s *Service) UpdateOwnProfile(ctx context.Context, c Caller, in ProfileInput) (store.User, error) {
	u, err := s.q.GetUser(ctx, c.Actor.ID)
	if err != nil {
		return u, notFound("La cuenta no existe.")
	}
	return s.updateProfile(ctx, c, u, in)
}

func (s *Service) mustAgent(ctx context.Context, c Caller, agent store.User) error {
	if agent.Kind != "agent" || agent.DeletedAt.Valid {
		return invalid("Esa cuenta no es un agente.")
	}
	return s.must(ctx, c, authz.AgentManage, authz.AgentRes(agent), agent.ResponsibleOrgID, "agent", agent.Handle)
}

func (s *Service) updateProfile(ctx context.Context, c Caller, u store.User, in ProfileInput) (store.User, error) {
	in.DisplayName, in.Bio = strings.TrimSpace(in.DisplayName), strings.TrimSpace(in.Bio)
	in.Company, in.Location = strings.TrimSpace(in.Company), strings.TrimSpace(in.Location)
	if in.DisplayName == "" {
		return u, invalid("El nombre para mostrar no puede quedar vacío.")
	}
	if utf8.RuneCountInString(in.DisplayName) > 80 || utf8.RuneCountInString(in.Bio) > 500 {
		return u, invalid("El nombre admite hasta 80 caracteres y la biografía hasta 500.")
	}
	if utf8.RuneCountInString(in.Company) > 80 || utf8.RuneCountInString(in.Location) > 80 {
		return u, invalid("La organización y el lugar admiten hasta 80 caracteres.")
	}
	if in.DisplayName != u.DisplayName {
		if !c.Actor.Admin && Impersonates(in.DisplayName) {
			return u, impersonationError(in.DisplayName)
		}
		if err := CheckVisibleName(ctx, s.q, in.DisplayName, u.Handle); err != nil {
			return u, err
		}
	}
	var out store.User
	err := s.tx(ctx, nil, func(q *store.Queries) (err error) {
		if err := q.SetUserAbout(ctx, store.SetUserAboutParams{ID: u.ID, Company: in.Company, Location: in.Location}); err != nil {
			return err
		}
		if out, err = q.UpdateProfile(ctx, store.UpdateProfileParams{ID: u.ID, DisplayName: in.DisplayName, Bio: in.Bio}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{Action: audit.AgentUpdated, ResourceKind: u.Kind, ResourceID: u.Handle, IP: c.IP}.By(c.Actor))
	})
	return out, err
}

// SetPhoto guarda la foto de perfil (ya procesada) de la propia cuenta o de un agente que se gestiona; con p nil la quita.
func (s *Service) SetPhoto(ctx context.Context, c Caller, u store.User, p *avatar.Photo) error {
	if u.ID != c.Actor.ID {
		if err := s.mustAgent(ctx, c, u); err != nil {
			return err
		}
	}
	return s.tx(ctx, nil, func(q *store.Queries) error {
		if p == nil {
			if n, err := q.DeleteAvatar(ctx, u.ID); err != nil || n == 0 {
				return err
			}
		} else if err := q.UpsertAvatar(ctx, store.UpsertAvatarParams{UserID: u.ID, Hash: p.Hash, ContentType: p.ContentType, Large: p.Large, Small: p.Small}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{Action: audit.AgentUpdated, ResourceKind: u.Kind, ResourceID: u.Handle, IP: c.IP}.By(c.Actor))
	})
}

// SetAgentDisabled desactiva o reactiva a un agente. Al desactivarlo se revocan sus tokens, sesiones y autorizaciones.
func (s *Service) SetAgentDisabled(ctx context.Context, c Caller, agent store.User, disabled bool) error {
	if agent.Kind != "agent" || agent.DeletedAt.Valid {
		return invalid("Esa cuenta no es un agente.")
	}
	if err := s.must(ctx, c, authz.AgentManage, authz.AgentRes(agent), agent.ResponsibleOrgID, "agent", agent.Handle); err != nil {
		return err
	}
	ctx = cutEverywhere(ctx)
	return s.tx(ctx, nil, func(q *store.Queries) error {
		at := pgtype.Timestamptz{}
		if disabled {
			if err := lockOut(ctx, q, agent.ID); err != nil {
				return err
			}
			at = ts(s.now())
		} else if agent.ResponsibleUserID != nil {
			if err := s.agentRoom(ctx, q, c, *agent.ResponsibleUserID, agent.ID); err != nil {
				return err
			}
		}
		if err := q.SetUserDisabled(ctx, store.SetUserDisabledParams{ID: agent.ID, DisabledAt: at}); err != nil {
			return err
		}
		detail := map[string]any{"desactivado": disabled}
		if disabled {
			by := c.Actor.ID
			cut, err := RevokeAccess(ctx, q, Cut{User: agent.ID, By: &by, Reason: "agente desactivado"})
			if err != nil {
				return err
			}
			detail = cut.detail(detail)
		}
		return audit.Write(ctx, q, audit.Event{OrgID: agent.ResponsibleOrgID, Action: audit.AgentDisabled, ResourceKind: "agent", ResourceID: agent.Handle, IP: c.IP,
			Detail: detail}.By(c.Actor))
	})
}
