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
	"sync"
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
	"jighub/internal/campoerr"
	"jighub/internal/claves"
	"jighub/internal/db"
	"jighub/internal/hechos"
	"jighub/internal/idioma"
	"jighub/internal/miembros"
	"jighub/internal/nombres"
	"jighub/internal/purgados"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/scope"
	"jighub/internal/store"
	"jighub/internal/textos"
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
	// Tope son las cifras del tope de texto o de abiertos que se pasó; nil si el «no» no es de esos o no tiene cifra.
	Tope *Tope
	// texto es el «no» en los dos idiomas, sin datos o con ellos: idioma.Mensaje y auth.Mensaje lo encuentran con Unwrap.
	texto error
	// ver escribe el «no» con datos en el idioma de ctx.
	ver func(context.Context) string
}

// Tope son las cifras de un tope de lo que se escribe (escritura.go, topes_abiertos.go): la API las pone en `error.details`.
type Tope struct {
	Resource    string
	Limit, Used int64         // Used 0: no se sabe
	Unit        string        // bytes; vacío: cosas que se cuentan
	Window      time.Duration // cada cuánto cuenta, si es por tiempo
	How         string        // cómo se libera lo que no se libera solo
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

// Unwrap da el texto en los dos idiomas, si lo tiene.
func (e *Error) Unwrap() error { return e.texto }

// Mensaje es lo que hay que enseñar de err en el idioma de ctx. Msg y Error() siguen en español: es lo que reciben los
// programas.
func Mensaje(ctx context.Context, err error) string {
	var e *Error
	if errors.As(err, &e) && e.ver != nil {
		return e.ver(ctx)
	}
	return idioma.Mensaje(ctx, err)
}

var enEspanol = idioma.Con(context.Background(), string(idioma.ES))

// errFijo es un «no» sin datos.
func errFijo(kind Kind, t idioma.Texto) *Error {
	return &Error{Kind: kind, Msg: t.En(idioma.ES), texto: idioma.NuevoError(t)}
}

// errVisto es un «no» que se escribe en el idioma de quien lo ve.
func errVisto(kind Kind, ver func(context.Context) string) *Error {
	return &Error{Kind: kind, Msg: ver(enEspanol), ver: ver, texto: visto(ver)}
}

// visto lleva un «no» con datos hasta quien lo pinta sin saber que es de este paquete.
type visto func(context.Context) string

func (v visto) Error() string                      { return v(enEspanol) }
func (v visto) Mensaje(ctx context.Context) string { return v(ctx) }

// invalidFrom es un «no» con el mensaje de err, en el idioma de quien lo ve.
func invalidFrom(err error) error {
	return errVisto(KindInvalid, func(ctx context.Context) string { return capitalize(idioma.Mensaje(ctx, err)) + "." })
}

func errCon1[A any](kind Kind, t idioma.Con1[A], a A) *Error {
	return errVisto(kind, func(ctx context.Context) string { return t.T(ctx, a) })
}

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
	e.Detail = map[string]any{"recurso": string(ex.Resource), "límite": ex.Limit, "uso": ex.Used, "plan": ex.PlanKey, "ajuste_manual": ex.Manual} // idioma: no, auditoría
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
	// InstallOrg es el nombre corto de la organización de la instalación (configuración): no se le puede cambiar (renombrar.go).
	InstallOrg string
	// FreeOrgs es cuántas organizaciones gratis puede crear cada persona además de su espacio personal (0: sin límite).
	FreeOrgs int
	// Sink recibe lo que de la visibilidad de un proyecto también vive en jig (si es público). nil: nadie más lo guarda.
	Sink VisibilitySink
	// told es, por nombre de jig, el último `public_project` que este proceso mandó (publico.go).
	told sync.Map
	// Secrets mira la historia antes de que un proyecto lo vea más gente. nil: no se mira (sin jig no hay historia).
	Secrets *claves.Service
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
	// TransferFits dice si al dueño de la organización `to` le cabe un proyecto que se le traspasa; ProjectMoved reparte el
	// espacio después (traspaso.go). nil: sin topes de espacio.
	TransferFits func(ctx context.Context, p store.Project, to uuid.UUID) error
	ProjectMoved func(ctx context.Context, p store.Project)
	// RunnerRevoked avisa a jigd de un runner que se revocó al cortar un acceso (cortar.go). nil: no se avisa a nadie.
	RunnerRevoked func(ctx context.Context, runner uuid.UUID, reason string)
	// OnAccessAsked se llama tras pedir alguien acceso a un proyecto (accesos_peticiones.go), para avisar. nil: no se avisa.
	OnAccessAsked func(ctx context.Context, p store.Project, by uuid.UUID)
	// OnOrgAccessAsked es lo mismo al pedir entrar en una organización (org_peticiones.go).
	OnOrgAccessAsked func(ctx context.Context, org store.Organization, by uuid.UUID)
	// OnTeamAnswered se llama tras contestar una petición de entrar a un equipo (equipos_peticiones.go), sea por la web o por la
	// API, para avisar a quien la hizo. nil: no se avisa.
	OnTeamAnswered func(ctx context.Context, n TeamAnswer)
	// OnTeamAsked se llama tras pedir una cuenta que se sume a otra a un equipo (equipos_agentes.go). nil: no se avisa.
	OnTeamAsked func(ctx context.Context, n TeamAsk)
	// OnInviteClosed se llama tras retirar una invitación por nombre, sea por la web o por la API, para quitar su aviso de los
	// pendientes de la persona invitada. nil: no se toca.
	OnInviteClosed func(ctx context.Context, id uuid.UUID)
	// OnHalt se llama tras parar un proyecto o unos agentes (parada.go), para avisar. nil: no se avisa.
	OnHalt func(ctx context.Context, n HaltNotice)
	// OnAgentState se llama tras parar, reanudar, pausar o quitar la pausa, para contarlo fuera. nil: no se cuenta.
	OnAgentState func(ctx context.Context, n AgentStateNotice)
	// OnRunsStopped para ya las tareas a las que un corte pidió cancelar. nil: las cierra el reloj de tareas.
	OnRunsStopped func(ctx context.Context, ids []uuid.UUID)
	// MaxAccounts es el tope de cuentas de la instalación (0: sin tope); lo aplica NewDirectoryAccount.
	MaxAccounts int
	// SignupsPerDay es el tope de altas por día (0: sin tope); también lo aplica NewDirectoryAccount.
	SignupsPerDay int
	// Purged anota las imágenes de issues que se van con una cuenta borrada, para que un respaldo anterior no las devuelva
	// (baja.go). nil: no se anota.
	Purged *purgados.List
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
	handleRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,38}$`)
	teamRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,38}$`)
)

// Reserved son los nombres que no pueden ser una organización ni un usuario porque son rutas de jighub.
var Reserved = map[string]bool{
	"legal": true, "reportar": true, "aplicaciones": true,
	"static": true, "assets": true, "sso": true, "enlace": true, "entrar": true, "registro": true, "recuperar": true, "salir": true, "salud": true,
	"proyectos": true, "ajustes": true, "api": true, "orgs": true, "oauth": true, "invitacion": true, "admin": true, "mcp": true,
	"jighub": true, "well-known": true, "agentes": true, "equipos": true, "colecciones": true, "para-empezar": true, "enviado": true, "buscar": true, "actividad": true, "insignias": true, "hoy": true, "preguntas": true,
	"scim": true, "para-mirar": true, "avisos": true, "issues": true, "propuestas": true, "por-revisar": true, "nuevo": true, "importar": true,
	"importaciones": true, "moderacion": true, "migrar": true, "migraciones": true, "traer": true, "hooks": true, "dispositivo": true, "idioma": true, "listo": true, "metrics": true, "sitemap": true, "paleta": true,
	"bienvenida": true, "ayuda": true, "avatar": true, "push": true, "pwa": true,
	// Lo sirve el proxy fuera de la aplicación (instalador de jig y, con jigd abierto, su API).
	"descargas": true,
	// Registros de paquetes (/registry/npm/, /registry/generic/).
	"registry": true,
	"v1":       true,
}

// ValidHandle comprueba el nombre de un usuario, agente u organización.
func ValidHandle(h string) error {
	if !handleRe.MatchString(h) {
		e := errFijo(KindInvalid, textos.OrgAErrHandleShape)
		e.Reason = HandleFormat
		return e
	}
	if Reserved[h] || strings.HasPrefix(h, DeletedHandlePrefix) {
		e := errCon1(KindInvalid, textos.OrgAErrReserved, h)
		e.Reason = HandleReserved
		return e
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
	return s.txRaw(ctx, org, func(in context.Context, tx pgx.Tx) error { return fn(in, store.New(tx)) })
}

// txRaw es txIn para quien además tiene que pasar la transacción a otro servicio.
func (s *Service) txRaw(ctx context.Context, org *uuid.UUID, fn func(ctx context.Context, tx pgx.Tx) error) error {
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
	work := func() error { return fn(in, tx) }
	if org != nil { // lo firmado hacia jigd sigue el cambio (corte_proyecto.go)
		work = func() error { return conCorteEnJigd(in, tx, *org, func() error { return fn(in, tx) }) }
	}
	if err := work(); err != nil {
		return asMemberDomain(asVetoed(err)) // la base no da acceso a quien la organización vetó, sea cual sea el camino
	}
	return asMemberDomain(tx.Commit(ctx)) // la regla de dominios se comprueba al confirmar
}

func isUnique(err error) bool { return store.IsUnique(err) }

func (s *Service) denied(ctx context.Context, c Caller, org *uuid.UUID, act authz.Action, kind, id string) error {
	s.au.Log(ctx, audit.Event{OrgID: org, Action: audit.AccessDenied, ResourceKind: kind, ResourceID: id, Result: audit.Denied, IP: c.IP,
		Detail: map[string]any{"acción": string(act)}}.By(c.Actor)) // idioma: no, auditoría
	agent, unmarked := c.Actor.Kind == "agent", c.Actor.Unmarked
	// Si lo que falta está en el token, pedir un rol no arregla nada.
	short := c.Actor.Token != nil && !c.Actor.Token.Carries(act) && !(agent && authz.NeedsOf(act).HumanOnly && !authz.IsTokenMarked(authz.TokenPermission(act)))
	return errVisto(KindForbidden, func(ctx context.Context) string {
		msg := authz.DeniedTextIn(ctx, act, agent)
		if short {
			return authz.MissingFromTokenTextIn(ctx, act)
		}
		if unmarked {
			msg += " " + textos.OrgBFaltaMarcaAdmin.T(ctx)
		}
		return msg
	})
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
	slug, name = strings.ToLower(strings.TrimSpace(slug)), strings.Join(strings.Fields(name), " ")
	if !c.Actor.IsHuman() || !(c.Actor.Admin || s.OpenOrgCreation) {
		err := s.denied(ctx, c, nil, "org.create", "org", slug)
		if c.Actor.IsHuman() && !c.Actor.Unmarked {
			// «No tienes permiso» a secas no dice a quién pedirla.
			es := authz.DeniedText("org.create", false) + " En esta instalación las organizaciones las crea quien la administra: pídesela." // idioma: no
			err = errVisto(KindForbidden, func(ctx context.Context) string {
				if idioma.Actual(ctx) == idioma.ES {
					return es
				}
				return textos.OrgAErrOrgsByAdmin.T(ctx)
			})
		}
		return store.Organization{}, err
	}
	if err := ValidHandle(slug); err != nil {
		return store.Organization{}, atField(err, badOrgSlug)
	}
	if name == "" {
		name = slug
	}
	if !orgNameFits(name) {
		return store.Organization{}, errOrgNameShape()
	}
	if !c.Actor.Admin && Impersonates(name) {
		return store.Organization{}, atField(impersonationError(name), badOrgName)
	}
	if err := CheckVisibleName(ctx, s.q, name, slug); err != nil {
		return store.Organization{}, atField(err, badOrgName)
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
		if err = miembros.Poner(ctx, q, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: actor.ID, Role: string(authz.RoleOwner)}); err != nil {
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
		visibility := "pública" // idioma: no, auditoría
		if private {
			visibility = "privada"
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgCreated, ResourceKind: "org", ResourceID: slug, IP: ip,
			Detail: map[string]any{"visibilidad": visibility}}.By(actor))
	})
	if isUnique(err) {
		return store.Organization{}, errCon1(KindConflict, textos.OrgAErrOrgExists, slug)
	}
	return org, err
}

func (s *Service) userByHandle(ctx context.Context, handle string) (store.User, error) {
	u, err := s.q.GetUserByHandle(ctx, strings.ToLower(strings.TrimSpace(handle)))
	if errors.Is(err, pgx.ErrNoRows) || err == nil && u.DeletedAt.Valid { // una cuenta borrada no se encuentra ni se reactiva
		msg := textos.OrgAErrNoAccount
		if strings.Contains(strings.TrimPrefix(handle, "@"), "@") { // escribió un correo: se le dice qué va aquí
			msg = textos.OrgAErrEmailNotName
		}
		return store.User{}, errCon1(KindNotFound, msg, handle)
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
		return atField(errFijo(KindInvalid, textos.OrgAErrChooseRole), badAnyRole)
	}
	u, err := s.userByHandle(ctx, handle)
	if err != nil {
		return err
	}
	if u.Kind == "agent" && role == authz.RoleOwner {
		return errFijo(KindInvalid, textos.OrgAErrAgentOrgOwner)
	}
	if u.DisabledAt.Valid {
		return errFijo(KindInvalid, textos.OrgAErrDeactivated)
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
			return errCon1(KindConflict, textos.OrgAErrAlreadyMember, u.Handle)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		roots := []uuid.UUID{u.ID}
		if u.ResponsibleUserID != nil {
			roots = append(roots, *u.ResponsibleUserID)
		}
		if err := RefuseVetoed(ctx, q, org.ID, roots...); err != nil {
			return err
		}
		if err := s.Quota.Check(ctx, q, org.ID, res, 1); err != nil {
			return AsQuotaError(err)
		}
		asked, err := askedToJoin(ctx, q, org.ID, u.ID)
		if err != nil {
			return err
		}
		if ask, err := s.mustAccept(ctx, q, c, org.ID, u); err != nil {
			return err
		} else if ask && !asked { // nombrar dueña así es la misma propuesta: aceptar la invitación es consentir
			if err := q.DeleteFormerMember(ctx, store.DeleteFormerMemberParams{OrgID: org.ID, UserID: u.ID}); err != nil {
				return err
			}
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
		if err := miembros.Poner(ctx, q, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: string(granted)}); err != nil {
			return err
		}
		if err := q.DeleteFormerMember(ctx, store.DeleteFormerMemberParams{OrgID: org.ID, UserID: u.ID}); err != nil {
			return err
		}
		if c.Actor.Admin {
			if err := q.MarkOrgMemberByAdmin(ctx, store.MarkOrgMemberByAdminParams{OrgID: org.ID, UserID: u.ID}); err != nil {
				return err
			}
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
		return atField(errFijo(KindInvalid, textos.OrgAErrChooseRole), badAnyRole)
	}
	can := s.allowed(c, authz.OrgMembersManage, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, []uuid.UUID{userID}, func(ctx context.Context, q *store.Queries) error {
		u, err := q.GetUser(ctx, userID)
		if err != nil {
			return errFijo(KindNotFound, textos.OrgAErrNoSuchAccount)
		}
		old, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: userID})
		if err != nil {
			return errCon1(KindNotFound, textos.OrgAErrNotMember, u.Handle)
		}
		if u.Kind == "agent" && role == authz.RoleOwner {
			return errFijo(KindInvalid, textos.OrgAErrAgentOrgOwner)
		}
		if old == string(authz.RoleOwner) && role != authz.RoleOwner {
			if n, err := q.CountOrgOwners(ctx, org.ID); err != nil {
				return err
			} else if n <= 1 {
				return errFijo(KindConflict, textos.OrgAErrNoOwnerLeft)
			}
		}
		if old != string(authz.RoleOwner) && offerOwner(c, userID, role) {
			if err := q.OfferOrgOwnership(ctx, store.OfferOrgOwnershipParams{OrgID: org.ID, UserID: userID, OfferedBy: c.Actor.ID}); err != nil {
				return err
			}
			return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.MemberRole, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
				Detail: map[string]any{"antes": old, "después": old, "propuesto": role}}.By(c.Actor)) // idioma: no, auditoría
		}
		if err := miembros.Poner(ctx, q, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: userID, Role: string(role)}); err != nil {
			return err
		}
		if err := q.ClearOwnerOffer(ctx, store.ClearOwnerOfferParams{OrgID: org.ID, UserID: userID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.MemberRole, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
			Detail: map[string]any{"antes": old, "después": role}}.By(c.Actor)) // idioma: no, auditoría
	})
}

// RemoveMember saca a alguien de la organización: pierde ahí sus equipos, sus accesos directos y todo lo que tenían sus
// agentes, sus máquinas y los tokens que emitió (RevokeAccess).
func (s *Service) RemoveMember(ctx context.Context, c Caller, org store.Organization, userID uuid.UUID) error {
	return s.removeMember(ctx, c, org, userID, authz.OrgMembersManage)
}

// removeMember es RemoveMember pidiendo act: la revisión de accesos quita con su propio permiso (revision_accesos.go), y con
// él no se quita a una dueña.
func (s *Service) removeMember(ctx context.Context, c Caller, org store.Organization, userID uuid.UUID, act authz.Action) error {
	selfLeave := c.Actor.ID == userID && c.Actor.IsHuman()
	if !selfLeave {
		if err := s.must(ctx, c, act, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
			return err
		}
	}
	const reason = "salió de la organización" // idioma: no, motivo que se guarda
	var cut CutDone
	var can permit // irse no pide permiso
	if !selfLeave {
		can = s.allowed(c, act, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	}
	err := s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		u, err := q.GetUser(ctx, userID)
		if err != nil {
			return errFijo(KindNotFound, textos.OrgAErrNoSuchAccount)
		}
		old, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: userID})
		if err != nil {
			return errCon1(KindNotFound, textos.OrgAErrNotMember, u.Handle)
		}
		if old == string(authz.RoleOwner) && act == authz.OrgAccessReview {
			return errCon1(KindConflict, textos.OrgAErrIsOwner, u.Handle)
		}
		if old == string(authz.RoleOwner) {
			if n, err := q.CountOrgOwners(ctx, org.ID); err != nil {
				return err
			} else if n <= 1 {
				return errFijo(KindConflict, textos.OrgAErrNoOwnerLeft)
			}
		}
		// Irse es cosa de cada quien; a una dueña el directorio no la puede quitar.
		if !selfLeave && old != string(authz.RoleOwner) {
			if err := refuseDirectoryOrgMember(ctx, q, org.ID, userID); err != nil {
				return err
			}
		}
		by := c.Actor.ID
		// Lo que tenía se guarda si la quita otra persona, para poder devolverlo (reincorporar.go).
		if !selfLeave && u.Kind == "person" {
			if err := s.rememberMember(ctx, q, org, userID, old, by); err != nil {
				return err
			}
		} else if err := q.DeleteFormerMember(ctx, store.DeleteFormerMemberParams{OrgID: org.ID, UserID: userID}); err != nil {
			return err
		}
		if cut, err = expel(ctx, q, Cut{User: userID, By: &by, Org: &org.ID, Reason: reason}); err != nil {
			return err
		}
		if !selfLeave { // expulsada: puede guardar un enlace sin usar
			n, err := annulUnclaimed(ctx, q, org.ID, u)
			if err != nil {
				return err
			}
			cut.Invitations += n
		}
		if err := q.SetOrgLeftBySelf(ctx, store.SetOrgLeftBySelfParams{OrgID: org.ID, UserID: userID, Departed: selfLeave}); err != nil {
			return err
		}
		if err := noticeCut(ctx, q, org, u.Handle, selfLeave, old == string(authz.RoleOwner), cut); err != nil {
			return err
		}
		if !selfLeave && !cut.tells(selfLeave, old == string(authz.RoleOwner)) { // si no, ya lo dice el aviso de seguridad
			if err := tellOrgRemoved(ctx, q, c, org, u, false); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.MemberRemoved, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
			Detail: cut.detail(map[string]any{"rol": old})}.By(c.Actor))
	})
	if err == nil {
		s.NotifyRevokedRunners(ctx, cut.Runners, reason)
	}
	return err
}

// ---- equipos ----

// CreateTeam crea un equipo en la organización.
func (s *Service) CreateTeam(ctx context.Context, c Caller, org store.Organization, slug, name, desc string) (store.Team, error) {
	if err := s.must(ctx, c, teamPerm(c), authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return store.Team{}, err
	}
	if err := s.mayCreateTeam(ctx, c, org); err != nil {
		return store.Team{}, err
	}
	slug, name = strings.ToLower(strings.TrimSpace(slug)), strings.TrimSpace(name)
	if !teamRe.MatchString(slug) {
		return store.Team{}, atField(errFijo(KindInvalid, textos.OrgAErrTeamSlug), badTeamSlug)
	}
	if name == "" {
		name = slug
	}
	if err := CheckVisibleName(ctx, s.q, name, org.Slug); err != nil {
		return store.Team{}, atField(err, badTeamName)
	}
	var t store.Team
	err := s.tx(ctx, &org.ID, func(q *store.Queries) (err error) {
		if t, err = q.CreateTeam(ctx, store.CreateTeamParams{OrgID: org.ID, Slug: slug, Name: name, Description: strings.TrimSpace(desc)}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamCreated, ResourceKind: "team", ResourceID: slug, IP: c.IP}.By(c.Actor))
	})
	if isUnique(err) {
		return store.Team{}, errCon1(KindConflict, textos.OrgAErrTeamExists, slug)
	}
	return t, err
}

// DeleteTeam borra un equipo (y con él los accesos que daba a proyectos). Sus subequipos quedan sin padre.
func (s *Service) DeleteTeam(ctx context.Context, c Caller, org store.Organization, teamID uuid.UUID) error {
	if err := s.must(ctx, c, teamPerm(c), authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if !c.Actor.IsHuman() {
		return errFijo(KindForbidden, textos.OrgAErrDeleteTeam)
	}
	can := s.allowed(c, teamPerm(c), authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		t, err := q.GetTeam(ctx, teamID)
		if err != nil || t.OrgID != org.ID {
			return errFijo(KindNotFound, textos.OrgAErrNoTeam)
		}
		children, err := childSlugs(ctx, q, org.ID, teamID)
		if err != nil {
			return err
		}
		if _, err := q.DeleteTeam(ctx, store.DeleteTeamParams{ID: teamID, OrgID: org.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamDeleted, ResourceKind: "team", ResourceID: t.Slug, IP: c.IP,
			Detail: withOrphans(nil, children)}.By(c.Actor))
	})
}

// errTeamAbove no nombra los proyectos: quien lo lee puede no verlos.
var errTeamAbove error = errFijo(KindForbidden, textos.OrgAErrTeamAbove)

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
	// Y lo que el equipo suma con roles propios.
	extras, err := q.CustomPermissionsOfTeam(ctx, team)
	if err != nil {
		return err
	}
	for _, x := range extras {
		ok, err := az.Holds(ctx, actor, authz.Action(x.Permission), authz.Resource{Kind: authz.KindProject, ProjectID: x.ProjectID})
		if err != nil {
			return err
		}
		if !ok {
			return errTeamAbove
		}
	}
	return nil
}

// AddTeamMember suma a un miembro de la organización a un equipo. Lo hace una persona que administra equipos o un mantenedor
// de ese equipo (equipos_peticiones.go), y en los dos casos tiene que tener ya lo que el equipo da. Un agente lo pide
// (equipos_agentes.go).
func (s *Service) AddTeamMember(ctx context.Context, c Caller, org store.Organization, teamID uuid.UUID, handle string) error {
	if !c.Actor.IsHuman() {
		return errAgentNoAdd
	}
	can, byMaintainer, err := s.teamMembersPermit(ctx, c, org, teamID)
	if err != nil {
		return err
	}
	u, err := s.userByHandle(ctx, handle)
	if err != nil {
		return err
	}
	err = s.locked(ctx, org.ID, can, receivers(u), func(ctx context.Context, q *store.Queries) error {
		if byMaintainer {
			if err := stillMaintains(ctx, q, c, org.ID, teamID); err != nil {
				return err
			}
		}
		t, err := teamOf(ctx, q, org.ID, teamID)
		if err != nil {
			return err
		}
		return addToTeam(ctx, q, c, org, t, u, byMaintainer)
	})
	if errors.Is(err, errTeamAbove) {
		_ = s.denied(ctx, c, &org.ID, authz.ProjectAccess, "org", org.Slug) // solo el rastro: el motivo es el de errTeamAbove
	}
	return err
}

// RemoveTeamMember saca a alguien de un equipo, y con ello deja de mantenerlo. Irse es cosa de cada persona (salir_equipo.go).
func (s *Service) RemoveTeamMember(ctx context.Context, c Caller, org store.Organization, teamID, userID uuid.UUID) error {
	leaving := s.leavesTeam(ctx, c, org, userID)
	var can permit
	var byMaintainer bool
	var err error
	if leaving {
		can, err = s.leaveTeamPermit(ctx, c, org)
	} else {
		can, byMaintainer, err = s.teamMembersPermit(ctx, c, org, teamID)
	}
	if err != nil {
		return err
	}
	return s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		if byMaintainer {
			if err := stillMaintains(ctx, q, c, org.ID, teamID); err != nil {
				return err
			}
		}
		t, err := teamOf(ctx, q, org.ID, teamID)
		if err != nil {
			return err
		}
		if byMaintainer || leaving {
			if fed, err := providerFills(ctx, q, org.ID, teamID); err != nil {
				return err
			} else if fed {
				return errTeamFedNoChange
			}
		}
		if !c.Actor.IsHuman() {
			if withdrawn, err := agentRemoval(ctx, q, c, org, t, userID); err != nil || withdrawn {
				return err
			}
		}
		if err := refuseDirectoryMember(ctx, q, org.ID, teamID, userID); err != nil {
			return err
		}
		if n, err := q.RemoveTeamMember(ctx, store.RemoveTeamMemberParams{TeamID: teamID, UserID: userID}); err != nil {
			return err
		} else if n == 0 {
			return errFijo(KindNotFound, textos.OrgAErrNotInTeam)
		}
		if userID != c.Actor.ID {
			if err := tellTeamLeft(ctx, q, c, org, t, userID); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamMemberRemoved, ResourceKind: "team", ResourceID: t.Slug, IP: c.IP,
			Detail: map[string]any{"usuario_id": userID}}.By(c.Actor))
	})
}

// ---- proyectos: registro, visibilidad y acceso ----

// RegisterOnlyAdmin es la respuesta a quien quiere registrar un proyecto de jig sin ser de la administración.
var RegisterOnlyAdmin = textos.OrgAErrRegisterAdmin.En(idioma.ES)

// RegisterOwned es la respuesta a quien quiere registrar un proyecto de jig que ya tiene dueño.
var RegisterOwned = textos.OrgAErrRegisterOwned.En(idioma.ES)

// Registrable deja de esos nombres de jig los que org puede registrar: ni tienen ya proyecto en jighub (tampoco uno a medias) ni
// son «cuenta.proyecto» de otra cuenta u organización. Registrar un nombre ajeno abriría una segunda puerta a su código.
func (s *Service) Registrable(ctx context.Context, org store.Organization, names []string) ([]string, error) {
	ctx = rls.Maintenance(ctx, "registro: de quién es ya cada nombre de jig") // idioma: no
	projects, err := s.q.ListAllProjects(ctx)
	if err != nil {
		return nil, err
	}
	reserved, err := s.q.ListReservedJigdNames(ctx)
	if err != nil {
		return nil, err
	}
	written, err := s.q.ListImportingJigdNames(ctx)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, p := range projects {
		taken[p.JigdProject] = true
	}
	for _, n := range append(reserved, written...) {
		taken[n] = true
	}
	var free []string
	for _, n := range names {
		if taken[n] {
			continue
		}
		if owner, _, dotted := strings.Cut(strings.ToLower(n), "."); dotted && owner != org.Slug {
			_, orgErr := s.q.GetOrgBySlug(ctx, owner)
			_, userErr := s.q.GetUserByHandle(ctx, owner)
			if orgErr == nil || userErr == nil {
				continue
			}
			if !errors.Is(orgErr, pgx.ErrNoRows) {
				return nil, orgErr
			}
			if !errors.Is(userErr, pgx.ErrNoRows) {
				return nil, userErr
			}
		}
		free = append(free, n)
	}
	return free, nil
}

// CreateProject registra en la organización un proyecto que ya existe en jigd; quien lo registra queda como su dueño. Solo la
// administración de la instalación: quien registra un nombre lee su código, así que ser dueño de una organización (hasta la
// personal) no basta. Los proyectos nuevos, importados y derivados no pasan por aquí: esos los escribe jig o los rechaza.
func (s *Service) CreateProject(ctx context.Context, c Caller, org store.Organization, slug, name, desc, jigdProject, visibility string) (store.Project, error) {
	if err := s.must(ctx, c, authz.OrgProjectCreate, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return store.Project{}, err
	}
	if !c.Actor.Admin {
		s.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: audit.AccessDenied, ResourceKind: "org", ResourceID: org.Slug, Result: audit.Denied, IP: c.IP,
			Detail: map[string]any{"acción": "registrar un proyecto de jig"}}.By(c.Actor)) // idioma: no, auditoría
		return store.Project{}, errFijo(KindForbidden, textos.OrgAErrRegisterAdmin)
	}
	if authz.DiskFull() {
		return store.Project{}, forbidden(authz.DiskFullMessage)
	}
	slug, name, jigdProject = strings.TrimSpace(slug), strings.TrimSpace(name), strings.TrimSpace(jigdProject)
	if !nombres.ValidProject(slug) || nombres.ReservedProject(slug) {
		return store.Project{}, campoerr.Con(errFijo(KindInvalid, textos.OrgAErrSlug), campoerr.Dato{Field: "slug", Expected: "letras, números, punto, guion y guion bajo, y no reservado"}) // idioma: no, dato de la API
	}
	if jigdProject == "" {
		jigdProject = nombres.Key(slug)
	}
	if !scope.ValidProject(jigdProject) { // jig no lo admitiría y su cierre se reintentaría sin fin
		return store.Project{}, campoerr.Con(errFijo(KindInvalid, textos.OrgAErrJigName), campoerr.Dato{Field: "jig_project", Expected: "letras, números, punto, guion y guion bajo, sin empezar por punto"}) // idioma: no, dato de la API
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
	if free, err := s.Registrable(ctx, org, []string{jigdProject}); err != nil {
		return store.Project{}, err
	} else if len(free) == 0 {
		s.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: audit.AccessDenied, ResourceKind: "org", ResourceID: org.Slug, Result: audit.Denied, IP: c.IP,
			Detail: map[string]any{"acción": "registrar un proyecto de jig", "proyecto_de_jig": jigdProject}}.By(c.Actor)) // idioma: no, auditoría
		return store.Project{}, errFijo(KindConflict, textos.OrgAErrRegisterOwned)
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
		if err = CheckVisibilityRule(ctx, q, org.ID, visibility); err != nil {
			return err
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
			Detail: map[string]any{"visibilidad": visibility, "proyecto_de_jig": jigdProject}}.By(c.Actor))
	})
	if err != nil {
		_ = s.Daily.Refund(ctx, ref) // no se registró nada
	}
	if isUnique(err) {
		return store.Project{}, errCon1(KindConflict, textos.OrgAErrProjectExists, slug)
	}
	QuotaRejected(ctx, s.q, err, audit.Event{IP: c.IP}.By(c.Actor))
	if err == nil {
		s.recordNew(context.WithoutCancel(ctx), jigdProject) // qué proyecto de jig se acaba de registrar
	}
	if err == nil && visibility == authz.VisPublic {
		if _, err := s.ApplyVisibility(context.WithoutCancel(ctx), c.Actor.Handle, jigdProject); err != nil {
			s.withdraw(ctx, c, p, authz.VisPrivate)
			return store.Project{}, errCon1(KindInvalid, textos.OrgAErrStayedPrivate, err)
		}
	} else if err == nil {
		s.ConfirmClosed(ctx, jigdProject)
	}
	if err == nil && visibility == authz.VisPublic { // crearlo público es publicar
		hechos.Anotar(ctx, s.q, p, hechos.Visibility, c.Actor, map[string]any{"from": "", "to": visibility})
		hechos.AvisarVisibilidad(ctx, s.q, p, c.Actor, "")
	}
	return p, err
}

func checkVisibility(v string) error {
	switch v {
	case authz.VisPrivate, authz.VisInternal, authz.VisPublic:
		return nil
	}
	return campoerr.Con(errFijo(KindInvalid, textos.OrgAErrVisibility), campoerr.Dato{Field: "visibility", Allowed: []string{authz.VisPrivate, authz.VisInternal, authz.VisPublic}})
}

// errAboveOrigin lo dice la base (jighub_tope_de_copia): la regla vive allí.
var errAboveOrigin = campoerr.Con(errFijo(KindInvalid, textos.OrgAErrAboveOrigin), campoerr.Dato{Field: "visibility", Expected: "como mucho la del original"}) // idioma: no, dato de la API

// SetVisibility cambia quién puede ver el proyecto. Sus copias nunca quedan por encima de él (docs/DECISIONES.md «Copias y
// visibilidad»). El orden con jig está en visibilidad.go.
//
// Antes de que lo vea más gente se mira toda su historia: con claves sin resolver no se cambia nada (*claves.Stop) salvo que
// allow confirme sus rutas.
func (s *Service) SetVisibility(ctx context.Context, c Caller, p store.Project, visibility string, allow ...string) (store.Project, error) {
	var hung bool
	return s.setVisibility(ctx, c, p, visibility, &hung, &reveal{allow: allow})
}

// reveal es lo que confirma quien abre un proyecto. nil en setVisibility: no se mira (se cierra, o se devuelve lo que ya era).
type reveal struct{ allow []string }

// restore devuelve un proyecto a la visibilidad que tenía antes de cerrarlo una suspensión o la moderación.
func (s *Service) restore(ctx context.Context, c Caller, p store.Project, visibility string) (store.Project, error) {
	var hung bool
	return s.setVisibility(ctx, c, p, visibility, &hung, nil)
}

// reviewReveal mira la historia si `visibility` abre más que la de ahora. looked dice que ya no hace falta volver a mirar.
func (s *Service) reviewReveal(ctx context.Context, p store.Project, visibility string, r *reveal) (confirmed *claves.Stop, looked bool, err error) {
	if r == nil || s.Secrets == nil {
		return nil, true, nil
	}
	cur, err := s.q.GetProjectByID(rls.WithOrg(ctx, p.OrgID), p.ID)
	if err != nil {
		return nil, false, err
	}
	if visibilityRank(visibility) <= visibilityRank(cur.Visibility) {
		return nil, false, nil
	}
	if confirmed, err = s.Secrets.Review(ctx, cur, r.allow); err != nil {
		var stop *claves.Stop
		if errors.As(err, &stop) {
			stop.Public = visibility == authz.VisPublic
		}
		return nil, false, err
	}
	return confirmed, true, nil
}

// setVisibility es SetVisibility para quien cierra varios seguidos: con jigHung no se llama a jig para cerrar (ya quedó apuntado
// en la base y se reintenta solo), y se enciende cuando jig tarda en fallar.
func (s *Service) setVisibility(ctx context.Context, c Caller, p store.Project, visibility string, jigHung *bool, r *reveal) (store.Project, error) {
	if err := s.must(ctx, c, authz.ProjectVisibility, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return p, err
	}
	if err := checkVisibility(visibility); err != nil {
		return p, err
	}
	if err := CheckInstanceVisibility(ctx, s.q, visibility); err != nil { // antes de abrir el espacio
		return p, err
	}
	confirmed, looked, err := s.reviewReveal(ctx, p, visibility, r)
	if err != nil {
		return p, err
	}
	if visibility == authz.VisPublic {
		org, err := s.q.GetOrg(ctx, p.OrgID)
		if err != nil {
			return p, err
		}
		if _, err := s.OpenOwnSpace(ctx, c, org, visibility); err != nil {
			return p, err
		}
	}
	// Las copias públicas bajan con su original (lo hace la base): se apuntan antes, para anotarlo en sus organizaciones.
	var copies []store.ListPublicCopiesRow
	if visibility != authz.VisPublic {
		var err error
		if copies, err = s.q.ListPublicCopies(rls.Maintenance(ctx, "visibilidad: las copias públicas que bajan con su original"), p.ID); err != nil { // idioma: no
			return p, err
		}
	}
	var out store.Project
	var before string // la de ahora, con la fila bloqueada: la de `p` puede ser vieja
	err = s.tx(ctx, &p.OrgID, func(q *store.Queries) (err error) {
		if visibility != authz.VisPrivate { // contra un cambio de las reglas de la organización (reglas.go)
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
			return errFijo(KindNotFound, textos.OrgAErrProjectGone)
		}
		if err != nil {
			return err
		}
		if cur.JigdDoubtMs != nil && visibility != authz.VisPrivate { // en duda no se abre (identidad.go)
			return errInDoubt
		}
		before = cur.Visibility
		if !looked && visibilityRank(visibility) > visibilityRank(before) { // cambió entre medias: no se abre sin mirar
			return errFijo(KindConflict, textos.OrgAErrVisibilityRace)
		}
		if visibilityRank(visibility) > visibilityRank(before) { // privilegios de los miembros (privilegios.go)
			if err := CheckMemberVisibility(ctx, q, c.Actor, p.OrgID, visibility); err != nil {
				return err
			}
		}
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
			if errors.As(err, &pe) && pe.ConstraintName == "jighub_regla_de_visibilidad" {
				return errAboveRule
			}
			return err
		}
		detail := map[string]any{"antes": before, "después": visibility} // idioma: no, auditoría
		confirmed.Audit(detail)
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectVisibility, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: detail}.By(c.Actor))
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
			return p, errCon1(KindInvalid, textos.OrgAErrJigRefused, err)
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
	case before == authz.VisPrivate && visibility == authz.VisPrivate && out.CreatedBy == nil:
		// La fila que dejó la sincronización puede no haber mandado en jig hasta esta línea: se cierra ya, sin esperar al
		// mantenimiento (ListJigdProjectVisibility).
		if !*jigHung {
			*jigHung = s.closeInJig(context.WithoutCancel(ctx), c.Actor.Handle, p.ID, out.JigdProject)
		}
	}
	if out.Visibility != before {
		hechos.Anotar(ctx, s.q, out, hechos.Visibility, c.Actor, map[string]any{"from": before, "to": out.Visibility})
		hechos.AvisarVisibilidad(ctx, s.q, out, c.Actor, before)
	}
	return out, nil
}

// CheckProjectName es lo que se le pide al nombre nuevo de un proyecto, para mirarlo antes de cambiar otra cosa.
func (s *Service) CheckProjectName(ctx context.Context, p store.Project, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return campoerr.Con(errFijo(KindInvalid, textos.OrgAErrProjectName), campoerr.Dato{Field: "name", Expected: "texto que no esté vacío"}) // idioma: no, dato de la API
	}
	if name == p.Name {
		return nil
	}
	return CheckVisibleName(ctx, s.q, name)
}

// UpdateProject cambia el nombre y la descripción.
func (s *Service) UpdateProject(ctx context.Context, c Caller, p store.Project, name, desc string) (store.Project, error) {
	if err := s.must(ctx, c, authz.ProjectSettings, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return p, err
	}
	name = strings.TrimSpace(name)
	if err := s.CheckProjectName(ctx, p, name); err != nil {
		return p, err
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
// quien no es de la organización ni tiene ya un acceso a su nombre se le invita. La fecha que tuviera el acceso se conserva.
func (s *Service) SetProjectUserRole(ctx context.Context, c Caller, p store.Project, handle string, role authz.Role) error {
	return s.SetProjectUserRoleUntil(ctx, c, p, handle, role, nil)
}

// SetProjectUserRoleUntil es SetProjectUserRole con la fecha en que caduca el acceso (nil: la que tuviera, o ninguna).
func (s *Service) SetProjectUserRoleUntil(ctx context.Context, c Caller, p store.Project, handle string, role authz.Role, until *time.Time) error {
	return s.setUserRole(ctx, c, p, handle, role, until, nil)
}

// setUserRole da el rol y, con custom, el rol propio cuya base es (sin él, quita el que hubiera).
func (s *Service) setUserRole(ctx context.Context, c Caller, p store.Project, handle string, role authz.Role, until *time.Time, custom *uuid.UUID) error {
	if !role.Valid() {
		return atField(errFijo(KindInvalid, textos.OrgAErrChooseRole), badAnyRole)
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
		return errFijo(KindInvalid, textos.OrgAErrAgentProjectOwner)
	}
	if u.DisabledAt.Valid {
		return errFijo(KindInvalid, textos.OrgAErrDeactivated)
	}
	if err := s.checkAccessDate(until, role); err != nil {
		return err
	}
	var runners []uuid.UUID
	can := permit{
		actor: c.Actor.ID,
		may: func(ctx context.Context, az *authz.Authorizer) bool {
			if custom != nil { // un rol propio no lo pone el responsable de un agente
				return az.Can(ctx, c.Actor, authz.ProjectAccess, authz.ProjectRes(p))
			}
			return az.CanGrant(ctx, c.Actor, p, u, role)
		},
		deny: func(ctx context.Context) error {
			return s.denied(ctx, c, &p.OrgID, authz.ProjectAccess, "project", p.Slug)
		},
	}
	err = s.locked(ctx, p.OrgID, can, receivers(u), func(ctx context.Context, q *store.Queries) (err error) {
		if err := stillEnabled(ctx, q, u.ID); err != nil {
			return err
		}
		by := c.Actor.ID
		// «Solo los dueños invitan a gente de fuera» (privilegios.go): a quien ya estaba solo se le puede bajar el rol.
		if blocked, err := outsideBlocked(ctx, q, c.Actor, p.OrgID, u); err != nil {
			return err
		} else if blocked {
			cur, err := q.DirectProjectRole(ctx, store.DirectProjectRoleParams{Project: p.ID, Member: u.ID})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if authz.Role(cur).Rank() <= role.Rank() {
				return errOutsideOwnersOnly
			}
		}
		if runners, err = retireExpired(ctx, q, p, u); err != nil {
			return err
		}
		detail := map[string]any{"usuario": u.Handle, "rol": role}
		if custom != nil {
			r, err := checkCustomGrant(ctx, q, c.Actor, p, *custom, role)
			if err != nil {
				return err
			}
			detail["rol_propio"] = r.Name
		}
		if ask, err := s.mustAcceptProject(ctx, q, c, p, u); err != nil {
			return err
		} else if ask {
			if custom != nil {
				return errFijo(KindInvalid, textos.OrgAErrCustomNeedsAccess)
			}
			inv, _, err := s.invite(ctx, q, newInvite{org: p.OrgID, project: &p.ID, user: u, role: role, by: &by, unlimited: c.Actor.Admin, until: until})
			if err != nil {
				return err
			}
			return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.InvitationCreated, ResourceKind: "invitation", ResourceID: inv.ID.String(), IP: c.IP,
				Detail: withDate(map[string]any{"usuario": u.Handle, "rol": role, "proyecto": p.Slug}, until)}.By(c.Actor))
		}
		var setBy *uuid.UUID
		if until != nil {
			setBy = &by
		}
		if err := giveRole(ctx, q, s.now(), p, u.ID, &by, setBy, granted(role, until)); err != nil {
			return err
		}
		if err := q.SetProjectUserCustomRole(ctx, store.SetProjectUserCustomRoleParams{Project: p.ID, Member: u.ID, CustomRoleID: custom}); err != nil {
			return err
		}
		if asked, err := q.AcceptAccessRequest(ctx, store.AcceptAccessRequestParams{DecidedBy: &by, ProjectID: p.ID, UserID: u.ID}); err != nil {
			return err
		} else if asked > 0 {
			detail["por_peticion"] = true
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectRoleSet, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: withDate(detail, until)}.By(c.Actor))
	})
	if err == nil {
		s.NotifyRevokedRunners(ctx, runners, accessExpiredReason)
	}
	return err
}

// SetProjectTeamRole da (o cambia) el rol de un equipo en un proyecto.
func (s *Service) SetProjectTeamRole(ctx context.Context, c Caller, p store.Project, teamID uuid.UUID, role authz.Role) error {
	return s.setTeamRole(ctx, c, p, teamID, role, nil)
}

// setTeamRole es setUserRole para un equipo.
func (s *Service) setTeamRole(ctx context.Context, c Caller, p store.Project, teamID uuid.UUID, role authz.Role, custom *uuid.UUID) error {
	if err := s.must(ctx, c, authz.ProjectAccess, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return err
	}
	if !role.Valid() {
		return atField(errFijo(KindInvalid, textos.OrgAErrChooseRole), badAnyRole)
	}
	can := s.allowed(c, authz.ProjectAccess, authz.ProjectRes(p), p.OrgID, "project", p.Slug)
	return s.locked(ctx, p.OrgID, can, nil, func(ctx context.Context, q *store.Queries) error {
		t, err := q.GetTeam(ctx, teamID)
		if err != nil || t.OrgID != p.OrgID {
			return errFijo(KindNotFound, textos.OrgAErrTeamOtherOrg)
		}
		by := c.Actor.ID
		detail := map[string]any{"equipo": t.Slug, "rol": role}
		if custom != nil {
			r, err := checkCustomGrant(ctx, q, c.Actor, p, *custom, role)
			if err != nil {
				return err
			}
			detail["rol_propio"] = r.Name
		}
		if err := q.SetProjectTeamRole(ctx, store.SetProjectTeamRoleParams{OrgID: p.OrgID, ProjectID: p.ID, TeamID: &teamID, Role: string(role), CreatedBy: &by}); err != nil {
			return err
		}
		if err := q.SetProjectTeamCustomRole(ctx, store.SetProjectTeamCustomRoleParams{Project: p.ID, TeamID: teamID, CustomRoleID: custom}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectRoleSet, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: detail}.By(c.Actor))
	})
}

// LeaveProject quita a quien lo pide los accesos que tiene a su nombre en un proyecto: a cualquiera lo pueden meter sin que
// acepte y tiene que poder salir. Lo que le llega por un equipo o por la organización se deja saliendo de ella. Corta lo que
// se apoyaba en ese acceso, como al caducar (cutRemoved).
func (s *Service) LeaveProject(ctx context.Context, c Caller, p store.Project) error {
	if !c.Actor.IsHuman() {
		return s.denied(ctx, c, &p.OrgID, authz.ProjectAccess, "project", p.Slug)
	}
	// Con un token (jh, la API, MCP), solo si la persona marcó project.leave.
	if c.Actor.Token != nil && !s.az.Can(ctx, c.Actor, authz.ProjectLeave, authz.ProjectRes(p)) {
		return s.denied(ctx, c, &p.OrgID, authz.ProjectLeave, "project", p.Slug)
	}
	can := permit{}                   // quitarse lo propio
	const reason = "dejó el proyecto" // idioma: no, motivo que se guarda
	var runners []uuid.UUID
	err := s.locked(ctx, p.OrgID, can, nil, func(ctx context.Context, q *store.Queries) error {
		if n, err := q.DeleteDirectProjectRoles(ctx, store.DeleteDirectProjectRolesParams{Project: p.ID, Member: c.Actor.ID}); err != nil {
			return err
		} else if n == 0 {
			return errFijo(KindNotFound, textos.OrgAErrNoDirectAccess)
		}
		u, err := q.GetUser(ctx, c.Actor.ID)
		if err != nil {
			return err
		}
		cut, err := cutRemoved(ctx, q, p, u, &u.ID, true, reason)
		if err != nil {
			return err
		}
		runners = cut.Runners
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectRoleGone, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: cut.detail(map[string]any{"salida": true})}.By(c.Actor))
	})
	if err == nil {
		s.NotifyRevokedRunners(ctx, runners, reason)
	}
	return err
}

// removeProjectRole es RemoveProjectRole dentro de la transacción de q, ya comprobado que c puede quitarlo. Devuelve los runners
// que dejan de valer, para avisarlos al terminar.
func removeProjectRole(ctx context.Context, q *store.Queries, c Caller, p store.Project, roleID uuid.UUID, reason string) (runners []uuid.UUID, err error) {
	holder, err := q.DeleteProjectRole(ctx, store.DeleteProjectRoleParams{ID: roleID, ProjectID: p.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errFijo(KindNotFound, textos.OrgAErrAccessGone)
	}
	if err != nil {
		return nil, err
	}
	detail := map[string]any{"acceso_id": roleID}
	if holder != nil { // nil: el acceso de un equipo
		u, err := q.GetUser(ctx, *holder)
		if err != nil {
			return nil, err
		}
		links, err := annulProjectLinks(ctx, q, p, u)
		if err != nil {
			return nil, err
		}
		cut, err := cutRemoved(ctx, q, p, u, &c.Actor.ID, false, reason)
		if err != nil {
			return nil, err
		}
		cut.Invitations += links
		runners, detail = cut.Runners, cut.detail(detail)
	}
	return runners, audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectRoleGone, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
		Detail: detail}.By(c.Actor))
}

// RemoveProjectRole quita un acceso (de una persona, un agente o un equipo). Un proyecto no se queda sin dueño:
// el dueño de la organización siempre puede entrar y arreglarlo. A una cuenta se le corta además lo que se apoyaba en el acceso,
// como al caducar (cutRemoved).
func (s *Service) RemoveProjectRole(ctx context.Context, c Caller, p store.Project, roleID uuid.UUID) error {
	if err := s.must(ctx, c, authz.ProjectAccess, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return err
	}
	can := s.allowed(c, authz.ProjectAccess, authz.ProjectRes(p), p.OrgID, "project", p.Slug)
	const reason = "le quitaron el acceso al proyecto" // idioma: no, motivo que se guarda
	var runners []uuid.UUID
	err := s.locked(ctx, p.OrgID, can, nil, func(ctx context.Context, q *store.Queries) (err error) {
		runners, err = removeProjectRole(ctx, q, c, p, roleID, reason)
		return err
	})
	if err == nil {
		s.NotifyRevokedRunners(ctx, runners, reason)
	}
	return err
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
		return store.User{}, errCon1(KindConflict, textos.OrgAErrNameTaken, in.Handle)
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
			return store.User{}, errFijo(KindInvalid, textos.OrgAErrAgentOrgRole)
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
			if err = miembros.Poner(ctx, q, store.UpsertOrgMemberParams{OrgID: in.Org.ID, UserID: agent.ID, Role: string(in.OrgRole)}); err != nil {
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
		return store.User{}, errCon1(KindConflict, textos.OrgAErrAccountExists, in.Handle)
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
	return s.updateProfile(ctx, c, agent, in, nil)
}

// UpdateOwnProfile cambia el perfil de quien lo pide.
func (s *Service) UpdateOwnProfile(ctx context.Context, c Caller, in ProfileInput) (store.User, error) {
	return s.UpdateOwnProfileWith(ctx, c, in, nil)
}

// UpdateOwnProfileWith es UpdateOwnProfile que, en la misma transacción, guarda con rest lo demás: entra todo o nada.
func (s *Service) UpdateOwnProfileWith(ctx context.Context, c Caller, in ProfileInput, rest func(context.Context) error) (store.User, error) {
	u, err := s.q.GetUser(ctx, c.Actor.ID)
	if err != nil {
		return u, errFijo(KindNotFound, textos.OrgAErrAccountGone)
	}
	return s.updateProfile(ctx, c, u, in, rest)
}

func (s *Service) mustAgent(ctx context.Context, c Caller, agent store.User) error {
	if agent.Kind != "agent" || agent.DeletedAt.Valid {
		return errFijo(KindInvalid, textos.OrgAErrNotAgent)
	}
	return s.must(ctx, c, authz.AgentManage, authz.AgentRes(agent), agent.ResponsibleOrgID, "agent", agent.Handle)
}

// MaxDisplayName es cuántos caracteres admite el nombre visible, al crear la cuenta por correo y al editar el perfil.
const MaxDisplayName = 80

func (s *Service) updateProfile(ctx context.Context, c Caller, u store.User, in ProfileInput, rest func(context.Context) error) (store.User, error) {
	in.DisplayName, in.Bio = strings.TrimSpace(in.DisplayName), strings.TrimSpace(in.Bio)
	in.Company, in.Location = strings.TrimSpace(in.Company), strings.TrimSpace(in.Location)
	if in.DisplayName == "" {
		return u, errFijo(KindInvalid, textos.OrgAErrEmptyName)
	}
	if utf8.RuneCountInString(in.DisplayName) > MaxDisplayName || utf8.RuneCountInString(in.Bio) > 500 {
		return u, errFijo(KindInvalid, textos.OrgAErrNameBioLong)
	}
	if utf8.RuneCountInString(in.Company) > 80 || utf8.RuneCountInString(in.Location) > 80 {
		return u, errFijo(KindInvalid, textos.OrgAErrCompanyLong)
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
	err := s.txIn(ctx, nil, func(ctx context.Context, q *store.Queries) (err error) {
		if err := q.SetUserAbout(ctx, store.SetUserAboutParams{ID: u.ID, Company: in.Company, Location: in.Location}); err != nil {
			return err
		}
		if out, err = q.UpdateProfile(ctx, store.UpdateProfileParams{ID: u.ID, DisplayName: in.DisplayName, Bio: in.Bio}); err != nil {
			return err
		}
		if err := audit.Write(ctx, q, audit.Event{Action: audit.AgentUpdated, ResourceKind: u.Kind, ResourceID: u.Handle, IP: c.IP}.By(c.Actor)); err != nil || rest == nil {
			return err
		}
		return rest(ctx)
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
		return errFijo(KindInvalid, textos.OrgAErrNotAgent)
	}
	if err := s.must(ctx, c, authz.AgentManage, authz.AgentRes(agent), agent.ResponsibleOrgID, "agent", agent.Handle); err != nil {
		return err
	}
	ctx = cutEverywhere(ctx)
	var stopped []uuid.UUID
	err := s.tx(ctx, nil, func(q *store.Queries) error {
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
			cut, err := RevokeAccess(ctx, q, Cut{User: agent.ID, By: &by, Reason: "agente desactivado", Stop: StoppedAgent})
			if err != nil {
				return err
			}
			detail, stopped = cut.detail(detail), cut.Runs
		}
		return audit.Write(ctx, q, audit.Event{OrgID: agent.ResponsibleOrgID, Action: audit.AgentDisabled, ResourceKind: "agent", ResourceID: agent.Handle, IP: c.IP,
			Detail: detail}.By(c.Actor))
	})
	if err == nil {
		s.stopRuns(ctx, stopped)
	}
	return err
}
