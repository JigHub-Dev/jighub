// Package deployments son los entornos y despliegues de un proyecto (docs/diseno/despliegues.md): qué @N del tronco está en
// cada sitio, quién lo puso y qué falta por subir.
//
// jighub no ejecuta nada ni entra en ningún servidor: apunta, autoriza y avisa. Un entorno protegido solo frena de verdad si
// el guion de quien despliega pregunta antes. Los permisos se deciden aquí, una sola vez para la web y la API; quién puede ver
// lo decide quien llama con CanView.
package deployments

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/db"
	"jighub/internal/horario"
	"jighub/internal/idioma"
	"jighub/internal/mensaje"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// Topes.
const (
	MaxEnvironments = 10
	MaxPerDay       = 500 // despliegues por proyecto en 24 horas
	PageSize        = 50
	MaxText         = 500 // nota, dirección y enlace al registro
	MaxDeployers    = 20
	MaxApprovals    = 6       // vistos buenos que puede pedir un entorno
	MaxExpireHours  = 90 * 24 // lo más que un pedido puede tardar en caducar
)

// Estados de un despliegue.
const (
	StateRequested  = "pedido" // espera visto bueno
	StateAuthorized = "autorizado"
	StateRunning    = "en_curso"
	StateOK         = "correcto"
	StateFailed     = "fallido"
	StateRejected   = "rechazado"
	StateCancelled  = "cancelado"
)

// Acciones que se avisan (webhook `deployment` y «recoger eventos»).
const (
	ActionRequested  = "requested"  // pide visto bueno
	ActionAuthorized = "authorized" // listo para aplicar
	ActionStatus     = "status"
	ActionRejected   = "rejected"
	ActionReady      = "ready"    // acabó la espera: ya puede empezar
	ActionApproval   = "approval" // un visto bueno de los varios que hacen falta
	ActionReminder   = "reminder" // sigue sin decidir
)

// advance son los estados desde los que se llega a cada uno con SetState.
var advance = map[string][]string{
	StateRunning:   {StateAuthorized},
	StateOK:        {StateAuthorized, StateRunning},
	StateFailed:    {StateAuthorized, StateRunning},
	StateCancelled: {StateRequested, StateAuthorized, StateRunning},
}

// Open dice si el estado todavía puede cambiar.
func Open(state string) bool {
	return state == StateRequested || state == StateAuthorized || state == StateRunning
}

var nameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

// Kind clasifica un fallo para responder con el código que toca.
type Kind int

const (
	KindInvalid Kind = iota + 1
	KindForbidden
	KindConflict
	KindNotFound
	KindRate
)

// Error es un fallo con un texto para la persona.
type Error struct {
	Kind Kind
	Code string
	Msg  string
	// Retry, en KindRate: cuánto falta para que vuelva a caber.
	Retry time.Duration
}

// RetryIn es cuánto falta para que vuelva a caber (tope.RetryIn); 0 si no es un tope por tiempo.
func (e *Error) RetryIn() time.Duration { return e.Retry }

func (e *Error) Error() string { return e.Msg }

func invalid(format string, a ...any) error {
	return &Error{Kind: KindInvalid, Code: "invalid", Msg: fmt.Sprintf(format, a...)}
}
func forbidden(msg string) error { return &Error{Kind: KindForbidden, Code: "forbidden", Msg: msg} }
func conflict(format string, a ...any) error {
	return &Error{Kind: KindConflict, Code: "conflict", Msg: fmt.Sprintf(format, a...)}
}
func notFound(msg string) error { return &Error{Kind: KindNotFound, Code: "not_found", Msg: msg} }

var errArchived = textos.EntregaAConTexto(&Error{Kind: KindConflict, Code: "archived", Msg: textos.EntregaBArchivado.En(idioma.ES)}, textos.EntregaBArchivado)

// invalidB, forbiddenB, conflictB y notFoundB son invalid, forbidden, conflict y notFound con la frase en los dos idiomas; Msg
// sigue en español.
func invalidB(t idioma.Texto) error {
	return textos.EntregaAConTexto(invalid("%s", t.En(idioma.ES)), t)
}
func forbiddenB(t idioma.Texto) error { return textos.EntregaAConTexto(forbidden(t.En(idioma.ES)), t) }
func conflictB(t idioma.Texto) error {
	return textos.EntregaAConTexto(conflict("%s", t.En(idioma.ES)), t)
}
func notFoundB(t idioma.Texto) error { return textos.EntregaAConTexto(notFound(t.En(idioma.ES)), t) }
func forbiddenEntregaB(f textos.EntregaAFrase) error {
	return textos.EntregaAConFrase(forbidden(f.ES()), f)
}

// Who es quien actúa: su actor de autorización (con el alcance del token, si vino con uno), el nombre del token y la IP.
type Who struct {
	Actor     authz.Actor
	TokenName string
	IP        string
}

// Person es una persona elegida para desplegar en un entorno.
type Person struct {
	ID     uuid.UUID
	Handle string
}

// Environment es un sitio donde se despliega.
type Environment struct {
	ID            uuid.UUID
	Name, URL     string
	Position      int
	PeopleOnly    bool
	NeedsApproval bool
	VerifiedOnly  bool // solo admite @N que la verificación ya pasó
	Deployers     []Person
	DeployerTeams []string // equipos elegidos para desplegar, «organización/equipo»
	Removed       bool

	WaitMinutes    int               // espera programada desde que se pide; 0: ninguna
	Window         *horario.Schedule // cuándo puede empezar un despliegue; nil: siempre
	RespectsFreeze bool              // no empieza mientras el proyecto está congelado

	ApprovalsRequired int  // vistos buenos que hacen falta cuando pide visto bueno
	ExpireHours       int  // horas que un pedido puede esperar antes de cancelarse; 0: nunca
	OneAtATime        bool // uno en curso a la vez, y un pedido nuevo sustituye al que esperaba

	RequiresPrevious bool // solo admite lo que ya está en el entorno anterior
	PreviousMinutes  int  // y solo empieza cuando lleva allí este tiempo; 0: ninguno
	ReleasedOnly     bool // solo admite un @N con versión publicada
	AutoRollback     bool // pide solo volver atrás si el despliegue o sus checks fallan (atras.go)

	AutoRequest string            // de dónde pide solo (AutoVerified…); vacío: no pide solo
	Variables   map[string]string // sin secretos: las lee quien ve el proyecto
	// RunTimeoutMinutes: lo que puede estar en curso antes de darse por fallido; 0, sin límite.
	RunTimeoutMinutes int
	// AuthorsExcluded: quien escribió lo que entra no da el visto bueno, tampoco en lo pedido por una persona (propios.go).
	AuthorsExcluded bool
	PublicBadge     bool     // hay una insignia con el @N puesto, para quien vea el proyecto sin cuenta
	Approvers       []string // personas y equipos elegidos para el visto bueno; vacío: cualquiera con permiso de aprobar
	approverIDs     []uuid.UUID
	approverTeamIDs []uuid.UUID
	deployerTeamIDs []uuid.UUID

	LockedAt   time.Time // cero si no está bloqueado
	LockedBy   string    // lo rellenan Environment y Environments
	LockReason string
	lockedByID uuid.UUID
}

// Locked dice si el entorno está bloqueado.
func (e Environment) Locked() bool { return !e.LockedAt.IsZero() }

// Required son los vistos buenos que necesita un pedido en este entorno. Uno que no pide visto bueno pide uno solo cuando el
// pedido retira cambios.
func (e Environment) Required() int {
	if e.NeedsApproval && e.ApprovalsRequired > 1 {
		return e.ApprovalsRequired
	}
	return 1
}

// Protected dice si el entorno pone alguna condición además del permiso de desplegar.
func (e Environment) Protected() bool {
	return e.PeopleOnly || e.NeedsApproval || e.VerifiedOnly || e.WaitMinutes > 0 || e.Window != nil || e.RespectsFreeze || e.RequiresPrevious || e.PreviousMinutes > 0 || e.ReleasedOnly
}

// Deployment es un despliegue apuntado.
type Deployment struct {
	ID            uuid.UUID
	Environment   string
	EnvRemoved    bool
	Tx            uint64
	State         string
	Rollback      bool
	LogURL        string
	Note          string
	OutcomeNote   string
	RequestedBy   string
	RequestedByID *uuid.UUID
	Agent         bool
	Token         string
	DecidedBy     string
	CreatedAt     time.Time
	DecidedAt     time.Time // cero si no pasó por visto bueno
	StartedAt     time.Time
	FinishedAt    time.Time
	NotBefore     time.Time // cero si no hay espera programada
	SkippedBy     string    // quién saltó la espera
	Waiting       bool      // autorizado y apuntado como esperando
	Released      bool      // solo en el aviso de que acabó la espera
	Approvals     int       // vistos buenos dados
	Required      int       // vistos buenos que hacen falta

	approvedBy  []uuid.UUID
	envID       uuid.UUID
	responsible []uuid.UUID
	replaces    *int64 // lo que había puesto cuando una persona lo autorizó, si era posterior
}

// Responsible son las cuentas que no pueden dar el visto bueno a este despliegue: quien lo pidió y quienes responden de él.
func (d Deployment) Responsible() []uuid.UUID { return slices.Clone(d.responsible) }

// ApprovedBy son las cuentas que ya dieron su visto bueno.
func (d Deployment) ApprovedBy() []uuid.UUID { return slices.Clone(d.approvedBy) }

// Event es un cambio de estado.
type Event struct {
	State, Actor, Token, Note string
	At                        time.Time
}

// Service es el servicio de entornos y despliegues.
type Service struct {
	q     store.Querier
	pool  *pgxpool.Pool
	authz *authz.Authorizer
	audit *audit.Recorder
	now   func() time.Time
	// OnEvent se llama con cada alta y cambio de estado, ya guardados. Nil no hace nada; los webhooks y los avisos se enganchan aquí.
	OnEvent func(ctx context.Context, p store.Project, d Deployment, action string, who Who)
	// OnLock se llama al bloquear (locked) o desbloquear un entorno, ya guardado. Nil no hace nada.
	OnLock func(ctx context.Context, p store.Project, environment string, locked bool, reason string, who Who)
	// Verified da el último @N del tronco principal que la verificación pasó (0: ninguno). Sin él, un entorno que solo
	// admite verificados no admite nada.
	Verified func(ctx context.Context, p store.Project) (uint64, error)
	// ByVerifier dice si la reversión revertTx la hizo el verificador (y no una persona).
	ByVerifier func(ctx context.Context, p store.Project, revertTx uint64) bool
	// Frozen da el motivo y el final de la congelación de todo el proyecto o del tronco principal que rige ahora; motivo vacío
	// si no hay. Nil no mira.
	Frozen func(ctx context.Context, p store.Project) (reason string, until time.Time, err error)
}

// New crea el servicio.
func New(q store.Querier, pool *pgxpool.Pool, az *authz.Authorizer, au *audit.Recorder) *Service {
	return &Service{q: q, pool: pool, authz: az, audit: au, now: time.Now}
}

// CanView: entornos y despliegues son de quien pertenece al proyecto o a su organización, nunca de un visitante, aunque el
// proyecto sea público (las direcciones internas no se publican).
func (s *Service) CanView(ctx context.Context, actor authz.Actor, p store.Project) bool {
	return s.authz.Member(ctx, actor, authz.ProjectRes(p))
}

// CanConfigure dice si actor puede añadir, cambiar y quitar entornos.
func (s *Service) CanConfigure(ctx context.Context, actor authz.Actor, p store.Project) bool {
	return !p.ArchivedAt.Valid && s.CanView(ctx, actor, p) && s.authz.Can(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p))
}

// canDeploy es la única regla de quién apunta y mueve un despliegue en un entorno.
func (s *Service) canDeploy(ctx context.Context, p store.Project, env Environment, who Who) error {
	if p.ArchivedAt.Valid {
		return errArchived
	}
	if !s.CanView(ctx, who.Actor, p) || !s.authz.Can(ctx, who.Actor, authz.ProjectDeploy, authz.ProjectRes(p)) {
		return forbiddenB(textos.EntregaBNoPuedesDesplegar)
	}
	if !who.Actor.Token.ReachesEnvironment(env.Name) {
		return forbiddenEntregaB(func(ctx context.Context) string {
			return textos.EntregaBTokenSoloEn.T(ctx, strings.Join(who.Actor.Token.DeployEnvironments, ", "), env.Name)
		})
	}
	if !env.PeopleOnly {
		return nil
	}
	if who.Actor.IsHuman() {
		ok, err := s.q.IsDeployer(ctx, store.IsDeployerParams{ProjectID: p.ID, EnvironmentID: env.ID, UserID: who.Actor.ID})
		if err == nil && !ok {
			ok, err = s.inTeams(ctx, env.deployerTeamIDs, who.Actor.ID)
		}
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
	}
	return forbiddenEntregaB(func(ctx context.Context) string { return textos.EntregaBSoloElegidas.T(ctx, env.Name) })
}

// Deploys dice en cuáles de esos entornos puede desplegar actor (para no ofrecer botones que van a fallar).
func (s *Service) Deploys(ctx context.Context, p store.Project, envs []Environment, who Who) map[string]bool {
	out := map[string]bool{}
	for _, e := range envs {
		out[e.Name] = s.canDeploy(ctx, p, e, who) == nil
	}
	return out
}

// ---------- entornos ----------

func envOf(r store.Environment) Environment {
	env := Environment{ID: r.ID, Name: r.Name, URL: r.Url, Position: int(r.Position), PeopleOnly: r.PeopleOnly, NeedsApproval: r.NeedsApproval, VerifiedOnly: r.VerifiedOnly, Removed: r.RemovedAt.Valid,
		WaitMinutes: int(r.WaitMinutes), Window: windowOf(r.WindowZone, r.WindowDays, r.WindowFrom, r.WindowTo), RespectsFreeze: r.RespectsFreeze,
		ApprovalsRequired: int(r.ApprovalsRequired), ExpireHours: int(r.ExpireHours), OneAtATime: r.OneAtATime,
		RequiresPrevious: r.RequiresPrevious, PreviousMinutes: int(r.PreviousMinutes), ReleasedOnly: r.ReleasedOnly, AutoRollback: r.AutoRollback, approverIDs: r.ApproverIds, approverTeamIDs: r.ApproverTeamIds,
		deployerTeamIDs: r.DeployerTeamIds,
		AutoRequest:     r.AutoRequest, Variables: decodeVariables(r.Variables), PublicBadge: r.PublicBadge,
		RunTimeoutMinutes: int(r.RunTimeoutMinutes), AuthorsExcluded: r.AuthorsExcluded}
	lockOf(r.LockedAt, r.LockedByID, r.LockReason, &env)
	return env
}

func (s *Service) withDeployers(ctx context.Context, p store.Project, envs []Environment) ([]Environment, error) {
	rows, err := s.q.ListDeployers(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	for i := range envs {
		for _, r := range rows {
			if r.EnvironmentID == envs[i].ID {
				envs[i].Deployers = append(envs[i].Deployers, Person{ID: r.UserID, Handle: r.Handle})
			}
		}
	}
	for i := range envs {
		if envs[i].Approvers, err = s.approverNames(ctx, p, envs[i]); err != nil {
			return nil, err
		}
		if envs[i].DeployerTeams, err = s.teamNames(ctx, p, envs[i].deployerTeamIDs); err != nil {
			return nil, err
		}
		if envs[i].lockedByID != uuid.Nil {
			u, err := s.q.GetUser(ctx, envs[i].lockedByID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
			envs[i].LockedBy = u.Handle
		}
	}
	return envs, nil
}

// Environments son los entornos vigentes, en su orden.
func (s *Service) Environments(ctx context.Context, p store.Project) ([]Environment, error) {
	rows, err := s.q.ListEnvironments(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Environment, 0, len(rows))
	for _, r := range rows {
		out = append(out, envOf(r))
	}
	return s.withDeployers(ctx, p, out)
}

// Environment es un entorno vigente por su nombre.
func (s *Service) Environment(ctx context.Context, p store.Project, name string) (Environment, error) {
	r, err := s.q.GetEnvironment(ctx, store.GetEnvironmentParams{ProjectID: p.ID, Name: strings.ToLower(strings.TrimSpace(name))})
	if errors.Is(err, pgx.ErrNoRows) {
		return Environment{}, notFoundB(textos.EntregaBNoHayEntorno)
	} else if err != nil {
		return Environment{}, err
	}
	envs, err := s.withDeployers(ctx, p, []Environment{envOf(r)})
	if err != nil {
		return Environment{}, err
	}
	return envs[0], nil
}

// EnvironmentInput es lo que se configura de un entorno. El nombre lo identifica y no cambia.
type EnvironmentInput struct {
	Name, URL     string
	Position      int
	PeopleOnly    bool
	NeedsApproval bool
	Deployers     []string // nombres de usuario y «organización/equipo»; solo cuentan con PeopleOnly
	VerifiedOnly  bool

	WaitMinutes int
	// La ventana: sin días no hay. Desde y hasta como «09:00»; iguales, el día entero.
	WindowZone           string
	WindowDays           []time.Weekday
	WindowFrom, WindowTo string
	RespectsFreeze       bool

	ApprovalsRequired int // 0 cuenta como 1
	ExpireHours       int
	OneAtATime        bool

	RequiresPrevious, ReleasedOnly bool
	PreviousMinutes                int // con más de 0, RequiresPrevious queda puesto
	AutoRollback                   bool
	Approvers                      []string // nombres de usuario y «organización/equipo»
	AutoRequest                    string
	Variables                      map[string]string
	PublicBadge                    bool
	RunTimeoutMinutes              int
	AuthorsExcluded                bool
}

// checkURL admite vacío o una dirección http(s) sin credenciales: jighub no guarda secretos de despliegue.
func checkURL(raw string, what idioma.Texto) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || utf8.RuneCountInString(raw) > MaxText || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, " \t\r\n") {
		return invalidEntregaA(func(ctx context.Context) string { return textos.EntregaBDireccionMala.T(ctx, what.T(ctx), MaxText) })
	}
	return nil
}

// deployers lee lo escrito en «quién despliega»: nombres de usuario y equipos como «organización/equipo».
func (s *Service) deployers(ctx context.Context, p store.Project, written []string) (users, teams []uuid.UUID, err error) {
	users, teams = []uuid.UUID{}, []uuid.UUID{}
	for _, h := range written {
		h = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(h), "@"))
		if h == "" {
			continue
		}
		if strings.Contains(h, "/") {
			id, err := s.teamNamed(ctx, p, h)
			if err != nil {
				return nil, nil, err
			}
			if !slices.Contains(teams, id) {
				teams = append(teams, id)
			}
			continue
		}
		u, err := s.q.GetUserByHandleLower(ctx, h)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, err
		}
		// El mismo texto si no existe y si no puede: no se averigua quién tiene cuenta.
		if err != nil || u.Kind == "agent" || !s.CanView(ctx, authz.ActorOf(u), p) || !s.authz.Can(ctx, authz.ActorOf(u), authz.ProjectDeploy, authz.ProjectRes(p)) {
			return nil, nil, invalidEntregaA(func(ctx context.Context) string { return textos.EntregaBNoPuedeDesplegar.T(ctx, h) })
		}
		if !slices.Contains(users, u.ID) {
			users = append(users, u.ID)
		}
	}
	if len(users)+len(teams) == 0 {
		return nil, nil, invalidB(textos.EntregaBEligeQuien)
	}
	if len(users) > MaxDeployers || len(teams) > MaxDeployers {
		return nil, nil, invalidEntregaA(func(ctx context.Context) string { return textos.EntregaBMaxElegidos.T(ctx, MaxDeployers, MaxDeployers) })
	}
	return users, teams, nil
}

// DeployerNames son los elegidos para desplegar como se escriben: personas y después equipos.
func (e Environment) DeployerNames() []string {
	var out []string
	for _, d := range e.Deployers {
		out = append(out, d.Handle)
	}
	return append(out, e.DeployerTeams...)
}

// DeployerIDs son las cuentas elegidas para desplegar, con las personas de sus equipos.
func (s *Service) DeployerIDs(ctx context.Context, e Environment) ([]uuid.UUID, error) {
	var out []uuid.UUID
	for _, d := range e.Deployers {
		out = append(out, d.ID)
	}
	for _, team := range e.deployerTeamIDs {
		members, err := s.q.ListTeamMembers(ctx, team)
		if err != nil {
			return nil, err
		}
		for _, m := range members {
			if m.Kind != "agent" && !slices.Contains(out, m.ID) {
				out = append(out, m.ID)
			}
		}
	}
	return out, nil
}

func (s *Service) inTx(ctx context.Context, fn func(q *store.Queries) error) error {
	t, err := db.Begin(ctx, s.pool)
	if err != nil {
		return err
	}
	defer func() { _ = t.Rollback(ctx) }()
	if err := fn(store.New(t)); err != nil {
		return err
	}
	return t.Commit(ctx)
}

// SaveEnvironment crea el entorno o, si ya existe uno con ese nombre, lo cambia. Dice si lo creó.
func (s *Service) SaveEnvironment(ctx context.Context, p store.Project, who Who, in EnvironmentInput) (Environment, bool, error) {
	if p.ArchivedAt.Valid {
		return Environment{}, false, errArchived
	}
	if !s.CanConfigure(ctx, who.Actor, p) {
		return Environment{}, false, forbiddenB(textos.EntregaBConfigurarPide)
	}
	in.Name, in.URL = strings.ToLower(strings.TrimSpace(in.Name)), strings.TrimSpace(in.URL)
	if !nameRe.MatchString(in.Name) {
		return Environment{}, false, invalidB(textos.EntregaBNombreEntorno)
	}
	if err := checkURL(in.URL, textos.EntregaBDireccionEntorno); err != nil {
		return Environment{}, false, err
	}
	if in.Position < 0 || in.Position > 999 {
		return Environment{}, false, invalidB(textos.EntregaBOrden)
	}
	if in.WaitMinutes < 0 || in.WaitMinutes > MaxWaitMinutes {
		return Environment{}, false, invalidEntregaA(func(ctx context.Context) string { return textos.EntregaBEspera.T(ctx, MaxWaitMinutes) })
	}
	if in.PreviousMinutes < 0 || in.PreviousMinutes > MaxWaitMinutes {
		return Environment{}, false, invalidEntregaA(func(ctx context.Context) string { return textos.EntregaBTiempoAnterior.T(ctx, MaxWaitMinutes) })
	}
	if in.PreviousMinutes > 0 { // para llevar allí un tiempo, tiene que estar allí
		in.RequiresPrevious = true
	}
	in.ApprovalsRequired = max(in.ApprovalsRequired, 1)
	if in.ApprovalsRequired > MaxApprovals {
		return Environment{}, false, invalidEntregaA(func(ctx context.Context) string { return textos.EntregaBMaxVistos.T(ctx, MaxApprovals) })
	}
	if in.ExpireHours < 0 || in.ExpireHours > MaxExpireHours {
		return Environment{}, false, invalidEntregaA(func(ctx context.Context) string { return textos.EntregaBCaducidad.T(ctx, MaxExpireHours) })
	}
	var window horario.Schedule // sin días, vacía
	if len(in.WindowDays) > 0 {
		var err error
		if window, err = horario.Parse(in.WindowZone, in.WindowDays, in.WindowFrom, in.WindowTo); err != nil {
			return Environment{}, false, invalidEntregaA(func(ctx context.Context) string {
				return textos.EntregaBVentanaMala.T(ctx, textos.EntregaAMensaje(ctx, err))
			})
		}
	}
	if in.AutoRequest != AutoNone && autoNotes[in.AutoRequest] == "" {
		return Environment{}, false, atField(invalidB(textos.EntregaBAutoMalo), badAuto)
	}
	if in.RunTimeoutMinutes < 0 || in.RunTimeoutMinutes > MaxRunMinutes {
		return Environment{}, false, invalidEntregaA(func(ctx context.Context) string { return textos.EntregaBLimiteEnCurso.T(ctx, MaxRunMinutes) })
	}
	variables, err := encodeVariables(in.Variables)
	if err != nil {
		return Environment{}, false, err
	}
	approverIDs, approverTeams, err := s.approvers(ctx, p, in.Approvers)
	if err != nil {
		return Environment{}, false, err
	}
	ids, deployTeams := []uuid.UUID{}, []uuid.UUID{}
	if in.PeopleOnly {
		var err error
		if ids, deployTeams, err = s.deployers(ctx, p, in.Deployers); err != nil {
			return Environment{}, false, err
		}
	}
	var row store.Environment
	created := false
	err = s.inTx(ctx, func(q *store.Queries) error {
		if err := q.LockEnvironments(ctx, p.ID); err != nil {
			return err
		}
		cur, err := q.GetEnvironment(ctx, store.GetEnvironmentParams{ProjectID: p.ID, Name: in.Name})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			n, err := q.CountEnvironments(ctx, p.ID)
			if err != nil {
				return err
			}
			if n >= MaxEnvironments {
				f := textos.EntregaAFrase(func(ctx context.Context) string { return textos.EntregaBMaxEntornos.T(ctx, MaxEnvironments) })
				return textos.EntregaAConFrase(&Error{Kind: KindConflict, Code: "limit", Msg: f.ES()}, f)
			}
			created = true
			row, err = q.InsertEnvironment(ctx, store.InsertEnvironmentParams{AuthorsExcluded: in.AuthorsExcluded, AutoRollback: in.AutoRollback, PreviousMinutes: int32(in.PreviousMinutes), DeployerTeamIds: deployTeams, RunTimeoutMinutes: int32(in.RunTimeoutMinutes), Variables: variables, PublicBadge: in.PublicBadge, AutoRequest: in.AutoRequest, ApproverIds: approverIDs, ApproverTeamIds: approverTeams, RequiresPrevious: in.RequiresPrevious, ReleasedOnly: in.ReleasedOnly, ApprovalsRequired: int32(in.ApprovalsRequired), ExpireHours: int32(in.ExpireHours), OneAtATime: in.OneAtATime,
				ProjectID: p.ID, Name: in.Name, Url: in.URL, Position: int32(in.Position), PeopleOnly: in.PeopleOnly, NeedsApproval: in.NeedsApproval, VerifiedOnly: in.VerifiedOnly,
				WaitMinutes: int32(in.WaitMinutes), WindowDays: int32(window.Days), WindowFrom: int32(window.From), WindowTo: int32(window.To), WindowZone: window.Zone, RespectsFreeze: in.RespectsFreeze})
			if err != nil {
				return err
			}
		case err != nil:
			return err
		default:
			row, err = q.UpdateEnvironment(ctx, store.UpdateEnvironmentParams{AuthorsExcluded: in.AuthorsExcluded, AutoRollback: in.AutoRollback, PreviousMinutes: int32(in.PreviousMinutes), DeployerTeamIds: deployTeams, RunTimeoutMinutes: int32(in.RunTimeoutMinutes), Variables: variables, PublicBadge: in.PublicBadge, AutoRequest: in.AutoRequest, ApproverIds: approverIDs, ApproverTeamIds: approverTeams, RequiresPrevious: in.RequiresPrevious, ReleasedOnly: in.ReleasedOnly, ApprovalsRequired: int32(in.ApprovalsRequired), ExpireHours: int32(in.ExpireHours), OneAtATime: in.OneAtATime,
				ProjectID: p.ID, ID: cur.ID, Url: in.URL, Position: int32(in.Position), PeopleOnly: in.PeopleOnly, NeedsApproval: in.NeedsApproval, VerifiedOnly: in.VerifiedOnly,
				WaitMinutes: int32(in.WaitMinutes), WindowDays: int32(window.Days), WindowFrom: int32(window.From), WindowTo: int32(window.To), WindowZone: window.Zone, RespectsFreeze: in.RespectsFreeze})
			if err != nil {
				return err
			}
		}
		if err := q.ClearDeployers(ctx, store.ClearDeployersParams{ProjectID: p.ID, EnvironmentID: row.ID}); err != nil {
			return err
		}
		for _, id := range ids {
			if err := q.AddDeployer(ctx, store.AddDeployerParams{EnvironmentID: row.ID, ProjectID: p.ID, UserID: id}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Environment{}, false, err
	}
	envs, err := s.withDeployers(ctx, p, []Environment{envOf(row)})
	if err != nil {
		return Environment{}, false, err
	}
	who2 := append([]string{}, envs[0].DeployerNames()...)
	s.record(ctx, p, who, audit.EnvironmentSaved, row.ID, map[string]any{"name": row.Name, "created": created, "people_only": row.PeopleOnly, "needs_approval": row.NeedsApproval, "verified_only": row.VerifiedOnly, "deployers": who2,
		"wait_minutes": row.WaitMinutes, "window": windowText(envs[0].Window), "respects_freeze": row.RespectsFreeze,
		"approvals_required": row.ApprovalsRequired, "expire_hours": row.ExpireHours, "one_at_a_time": row.OneAtATime,
		"requires_previous": row.RequiresPrevious, "previous_minutes": row.PreviousMinutes, "auto_rollback": row.AutoRollback, "released_only": row.ReleasedOnly, "approvers": envs[0].Approvers, "auto_request": row.AutoRequest,
		"variables": VariableNames(in.Variables), "insignia": row.PublicBadge, "authors_cannot_approve": row.AuthorsExcluded, "run_timeout_minutes": row.RunTimeoutMinutes})
	return envs[0], created, nil
}

// RemoveEnvironment quita el entorno: su historial se queda y lo que estuviera abierto queda cancelado.
func (s *Service) RemoveEnvironment(ctx context.Context, p store.Project, who Who, name string) error {
	if p.ArchivedAt.Valid {
		return errArchived
	}
	if !s.CanConfigure(ctx, who.Actor, p) {
		return forbiddenB(textos.EntregaBConfigurarPide)
	}
	env, err := s.Environment(ctx, p, name)
	if err != nil {
		return err
	}
	var cancelled []store.Deployment
	err = s.inTx(ctx, func(q *store.Queries) error {
		if err := q.LockEnvironments(ctx, p.ID); err != nil {
			return err
		}
		n, err := q.RemoveEnvironment(ctx, store.RemoveEnvironmentParams{ProjectID: p.ID, ID: env.ID})
		if err != nil {
			return err
		}
		if n == 0 {
			return notFoundB(textos.EntregaBEntornoYaNo)
		}
		if cancelled, err = q.CancelEnvironmentDeployments(ctx, store.CancelEnvironmentDeploymentsParams{ProjectID: p.ID, EnvironmentID: env.ID}); err != nil {
			return err
		}
		for _, d := range cancelled {
			if err := insertEvent(ctx, q, d, who, "", "El entorno se quitó."); err != nil { // idioma: no (se guarda con el despliegue)
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.record(ctx, p, who, audit.EnvironmentRemoved, env.ID, map[string]any{"name": env.Name, "cancelled": len(cancelled)})
	env.Removed = true
	for _, d := range cancelled {
		s.emit(ctx, p, deploymentOf(d, env), ActionStatus, who)
	}
	return nil
}

func (s *Service) record(ctx context.Context, p store.Project, who Who, action string, id uuid.UUID, detail map[string]any) {
	detail["project_id"] = p.ID.String()
	s.audit.Log(ctx, audit.Event{OrgID: &p.OrgID, Action: action, ResourceKind: "project", ResourceID: p.ID.String(), Result: audit.OK, IP: who.IP, Detail: detail}.By(who.Actor))
}

// ---------- despliegues ----------

func deploymentOf(r store.Deployment, env Environment) Deployment {
	at := func(t pgtype.Timestamptz) time.Time {
		if !t.Valid {
			return time.Time{}
		}
		return t.Time
	}
	return Deployment{ID: r.ID, Environment: env.Name, EnvRemoved: env.Removed, Tx: uint64(r.Tx), State: r.State, Rollback: r.Rollback,
		LogURL: r.LogUrl, Note: r.Note, OutcomeNote: r.OutcomeNote, RequestedBy: r.RequestedBy, RequestedByID: r.RequestedByID,
		Agent: r.RequestedAgent, Token: r.TokenName, DecidedBy: r.DecidedBy, CreatedAt: at(r.CreatedAt), DecidedAt: at(r.DecidedAt),
		StartedAt: at(r.StartedAt), FinishedAt: at(r.FinishedAt), NotBefore: at(r.NotBefore), SkippedBy: r.SkippedBy, Waiting: r.Held && r.State == StateAuthorized,
		Approvals: len(r.ApprovedByIds), Required: env.Required(), approvedBy: r.ApprovedByIds, replaces: r.ReplacesTx, envID: r.EnvironmentID, responsible: r.ResponsibleIds}
}

// envsByID son todos los entornos, también los quitados, para nombrar el historial.
func (s *Service) envsByID(ctx context.Context, p store.Project) (map[uuid.UUID]Environment, error) {
	rows, err := s.q.ListAllEnvironments(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]Environment, len(rows))
	for _, r := range rows {
		out[r.ID] = envOf(r)
	}
	return out, nil
}

// Get devuelve un despliegue.
func (s *Service) Get(ctx context.Context, p store.Project, id uuid.UUID) (Deployment, error) {
	r, err := s.q.GetDeployment(ctx, store.GetDeploymentParams{ProjectID: p.ID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Deployment{}, notFoundB(textos.EntregaBNoHayDespliegue)
	} else if err != nil {
		return Deployment{}, err
	}
	envs, err := s.envsByID(ctx, p)
	if err != nil {
		return Deployment{}, err
	}
	return deploymentOf(r, envs[r.EnvironmentID]), nil
}

// Events son los cambios de estado de un despliegue, del primero al último.
func (s *Service) Events(ctx context.Context, p store.Project, id uuid.UUID) ([]Event, error) {
	rows, err := s.q.ListDeploymentEvents(ctx, store.ListDeploymentEventsParams{ProjectID: p.ID, DeploymentID: id})
	if err != nil {
		return nil, err
	}
	out := make([]Event, 0, len(rows))
	for _, r := range rows {
		out = append(out, Event{State: r.State, Actor: r.Actor, Token: r.TokenName, Note: r.Note, At: r.CreatedAt.Time})
	}
	return out, nil
}

// History son los despliegues, el más nuevo primero, de todos los entornos o de uno. before es el último ya visto; next, el
// que hay que pasar para seguir (nil si no quedan).
func (s *Service) History(ctx context.Context, p store.Project, env *uuid.UUID, before *uuid.UUID, limit int) (out []Deployment, next *uuid.UUID, err error) {
	if limit <= 0 || limit > PageSize {
		limit = PageSize
	}
	arg := store.ListDeploymentsParams{ProjectID: p.ID, EnvironmentID: env, MaxRows: int32(limit) + 1}
	if before != nil {
		last, err := s.q.GetDeployment(ctx, store.GetDeploymentParams{ProjectID: p.ID, ID: *before})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, invalidB(textos.EntregaBNoHayPunto)
		} else if err != nil {
			return nil, nil, err
		}
		arg.BeforeAt, arg.BeforeID = last.CreatedAt, &last.ID
	}
	rows, err := s.q.ListDeployments(ctx, arg)
	if err != nil {
		return nil, nil, err
	}
	envs, err := s.envsByID(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		next = &rows[limit-1].ID
	}
	for _, r := range rows {
		out = append(out, deploymentOf(r, envs[r.EnvironmentID]))
	}
	return out, next, nil
}

// Request es un despliegue que se apunta.
type Request struct {
	Environment string
	Tx          uint64 // del tronco principal
	LogURL      string
	Note        string
	Rollback    bool
	// byEnvironment: la vuelta atrás que el entorno pide solo (atras.go). Lo que el entorno tiene puesto es el permiso de la
	// persona para retirar cambios, y no cancela lo que otros tenían esperando.
	byEnvironment bool
}

// Las decisiones que quedan en el historial de aprobaciones (kind de un evento).
const (
	DecisionApprove   = "approve"
	DecisionReject    = "reject"
	DecisionSkip      = "skip"      // saltó la espera
	DecisionExpire    = "expire"    // nadie decidió a tiempo
	DecisionSupersede = "supersede" // lo sustituyó un pedido nuevo
)

func insertEvent(ctx context.Context, q *store.Queries, d store.Deployment, who Who, kind, note string) error {
	var id *uuid.UUID // lo que hace jighub solo no tiene cuenta
	if who.Actor.ID != uuid.Nil {
		actor := who.Actor.ID
		id = &actor
	}
	return q.InsertDeploymentEvent(ctx, store.InsertDeploymentEventParams{DeploymentID: d.ID, ProjectID: d.ProjectID, State: d.State,
		ActorID: id, Actor: who.Actor.Handle, TokenName: who.TokenName, Note: note, Kind: kind})
}

// responsible son las cuentas que no pueden dar el visto bueno a lo que pide who: ella misma y, si es un agente, quien
// responde por él y quien le tenía dada una credencial al pedirlo (la misma atribución que internal/approvals). Quien emitió
// el token tampoco.
func (s *Service) responsible(ctx context.Context, who Who) ([]uuid.UUID, error) {
	if who.Actor.ID == uuid.Nil {
		return []uuid.UUID{}, nil
	}
	out := []uuid.UUID{who.Actor.ID}
	add := func(id uuid.UUID) {
		if id != uuid.Nil && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	if t := who.Actor.Token; t != nil && t.Issuer != nil {
		add(*t.Issuer)
	}
	if who.Actor.IsHuman() {
		return out, nil
	}
	u, err := s.q.GetUser(ctx, who.Actor.ID)
	if err != nil {
		return nil, err
	}
	if u.ResponsibleUserID != nil {
		add(*u.ResponsibleUserID)
	}
	at := pgtype.Timestamptz{Time: s.now(), Valid: true}
	backers, err := s.q.ListAgentLaunchers(ctx, store.ListAgentLaunchersParams{Agent: u.ID, Since: at, Until: at})
	if err != nil {
		return nil, err
	}
	for _, id := range backers {
		add(id)
	}
	return out, nil
}

// Request apunta un despliegue. Queda «pedido» si el entorno pide visto bueno y «autorizado» si no.
func (s *Service) Request(ctx context.Context, p store.Project, who Who, in Request) (Deployment, error) {
	env, err := s.Environment(ctx, p, in.Environment)
	if err != nil {
		return Deployment{}, err
	}
	if err := s.canDeploy(ctx, p, env, who); err != nil {
		return Deployment{}, err
	}
	return s.request(ctx, p, env, who, in)
}

// request apunta el pedido con las condiciones del entorno. Quién puede pedirlo lo comprobó quien llama (o es jighub, que pide
// solo lo que el entorno tiene configurado).
func (s *Service) request(ctx context.Context, p store.Project, env Environment, who Who, in Request) (Deployment, error) {
	in.LogURL, in.Note = strings.TrimSpace(in.LogURL), strings.TrimSpace(in.Note)
	if err := checkURL(in.LogURL, textos.EntregaBEnlaceRegistro); err != nil {
		return Deployment{}, atField(err, badLogURL)
	}
	if utf8.RuneCountInString(in.Note) > MaxText {
		return Deployment{}, atField(invalidEntregaA(func(ctx context.Context) string { return textos.EntregaBNotaMax.T(ctx, MaxText) }), badNote)
	}
	if in.Tx == 0 || in.Tx > 1<<62 {
		return Deployment{}, atField(invalidB(textos.EntregaBIndicaTx), badTx)
	}
	if _, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(in.Tx)}); errors.Is(err, pgx.ErrNoRows) {
		return Deployment{}, atField(invalidEntregaA(func(ctx context.Context) string { return textos.EntregaANoEnPrincipal.T(ctx, in.Tx) }), badTx)
	} else if err != nil {
		return Deployment{}, err
	}
	// Una vuelta atrás va a lo que ya estuvo puesto: no se le vuelve a pedir.
	if env.VerifiedOnly && !in.Rollback {
		if err := s.checkVerified(ctx, p, env.Name, in.Tx); err != nil {
			return Deployment{}, err
		}
	}
	if !in.Rollback {
		if err := s.checkPromotion(ctx, p, env, who, in.Tx); err != nil {
			return Deployment{}, err
		}
	}
	responsible, err := s.responsible(ctx, who)
	if err != nil {
		return Deployment{}, err
	}
	state := StateAuthorized
	if env.NeedsApproval {
		state = StateRequested
	}
	var row store.Deployment
	var superseded []store.Deployment
	err = s.inTx(ctx, func(q *store.Queries) error {
		if err := q.LockEnvironments(ctx, p.ID); err != nil {
			return err
		}
		// Se vuelve a leer con el cerrojo: quitarlo o protegerlo a la vez no se cuela.
		cur, err := q.GetEnvironment(ctx, store.GetEnvironmentParams{ProjectID: p.ID, Name: env.Name})
		if errors.Is(err, pgx.ErrNoRows) {
			return notFoundB(textos.EntregaBEntornoYaNo)
		} else if err != nil {
			return err
		}
		if cur.ID != env.ID || cur.NeedsApproval != env.NeedsApproval || cur.PeopleOnly != env.PeopleOnly || cur.VerifiedOnly != env.VerifiedOnly || int(cur.WaitMinutes) != env.WaitMinutes ||
			cur.RequiresPrevious != env.RequiresPrevious || cur.ReleasedOnly != env.ReleasedOnly {
			return conflictB(textos.EntregaBEntornoCambio)
		}
		n, err := q.CountDeploymentsSince(ctx, store.CountDeploymentsSinceParams{ProjectID: p.ID, Since: pgtype.Timestamptz{Time: s.now().Add(-24 * time.Hour), Valid: true}})
		if err != nil {
			return err
		}
		if n >= MaxPerDay {
			oldest, err := q.OldestDeploymentSince(ctx, store.OldestDeploymentSinceParams{ProjectID: p.ID, Since: pgtype.Timestamptz{Time: s.now().Add(-24 * time.Hour), Valid: true}})
			if err != nil {
				return err
			}
			wait := max(oldest.Time.Add(24*time.Hour).Sub(s.now()), time.Second)
			f := textos.EntregaAFrase(func(ctx context.Context) string { return textos.EntregaBTopeDia.T(ctx, MaxPerDay, tope.Wait(wait)) })
			return textos.EntregaAConFrase(&Error{Kind: KindRate, Code: "rate_limited", Retry: wait, Msg: f.ES()}, f)
		}
		if in.Rollback {
			open, err := q.ListOpenDeployments(ctx, p.ID)
			if err != nil {
				return err
			}
			for _, d := range open {
				if d.EnvironmentID == env.ID && d.Tx == int64(in.Tx) {
					return conflictEntregaA(func(ctx context.Context) string { return textos.EntregaBYaHayPedido.T(ctx, in.Tx, env.Name) })
				}
			}
		}
		floor, err := floorOf(ctx, q, p, env.Name)
		if err != nil {
			return err
		}
		var replaces *int64
		if in.Tx < floor { // retira cambios: lo decide una persona, pida o no visto bueno el entorno
			if withSession(who) || in.byEnvironment {
				f := int64(floor)
				replaces = &f
			} else {
				state = StateRequested
			}
		}
		if cur.OneAtATime && !in.byEnvironment {
			note := fmt.Sprintf("Lo sustituyó un pedido de @%d.", in.Tx) // idioma: no (se guarda con el despliegue)
			if superseded, err = q.SupersedeDeployments(ctx, store.SupersedeDeploymentsParams{Note: note, ProjectID: p.ID, EnvironmentID: env.ID, Tx: int64(in.Tx)}); err != nil {
				return err
			}
			for _, old := range superseded {
				if err := insertEvent(ctx, q, old, who, DecisionSupersede, note); err != nil {
					return err
				}
			}
		}
		var id *uuid.UUID // lo que jighub pide solo no es de ninguna cuenta
		if who.Actor.ID != uuid.Nil {
			actor := who.Actor.ID
			id = &actor
		}
		var notBefore pgtype.Timestamptz
		// Volver atrás no espera.
		if env.WaitMinutes > 0 && !in.Rollback && in.Tx >= floor {
			notBefore = pgtype.Timestamptz{Time: s.now().Add(time.Duration(env.WaitMinutes) * time.Minute), Valid: true}
		}
		row, err = q.InsertDeployment(ctx, store.InsertDeploymentParams{ReplacesTx: replaces, NotBefore: notBefore, ProjectID: p.ID, EnvironmentID: env.ID, Tx: int64(in.Tx), State: state,
			Rollback: in.Rollback, LogUrl: in.LogURL, Note: in.Note, RequestedByID: id, RequestedBy: who.Actor.Handle,
			RequestedAgent: id != nil && !who.Actor.IsHuman(), TokenName: who.TokenName, ResponsibleIds: responsible})
		if err != nil {
			return err
		}
		return insertEvent(ctx, q, row, who, "", "")
	})
	if err != nil {
		return Deployment{}, err
	}
	for _, old := range superseded {
		s.emit(ctx, p, deploymentOf(old, env), ActionStatus, who)
	}
	d := s.hold(ctx, p, env, deploymentOf(row, env))
	action := ActionAuthorized
	if d.State == StateRequested {
		action = ActionRequested
	}
	s.emit(ctx, p, d, action, who)
	return d, nil
}

// Rollback crea un pedido del @N correcto anterior al que hay en el entorno. Lo aplica el guion de quien despliega.
func (s *Service) Rollback(ctx context.Context, p store.Project, who Who, name string) (Deployment, error) {
	env, err := s.Environment(ctx, p, name)
	if err != nil {
		return Deployment{}, err
	}
	if err := s.canDeploy(ctx, p, env, who); err != nil {
		return Deployment{}, err
	}
	current, err := s.current(ctx, p)
	if err != nil {
		return Deployment{}, err
	}
	cur, ok := current[env.ID]
	if !ok {
		return Deployment{}, conflictEntregaA(func(ctx context.Context) string { return textos.EntregaBSinCorrecto.T(ctx, env.Name) })
	}
	prev, err := s.q.PreviousGoodDeployment(ctx, store.PreviousGoodDeploymentParams{ProjectID: p.ID, EnvironmentID: env.ID, Below: cur.Tx})
	if errors.Is(err, pgx.ErrNoRows) {
		return Deployment{}, conflictEntregaA(func(ctx context.Context) string { return textos.EntregaBSinAnterior.T(ctx, cur.Tx, env.Name) })
	} else if err != nil {
		return Deployment{}, err
	}
	return s.Request(ctx, p, who, Request{Environment: env.Name, Tx: uint64(prev.Tx), Rollback: true, Note: fmt.Sprintf("Volver de @%d a @%d.", cur.Tx, prev.Tx)}) // idioma: no (se guarda con el despliegue)
}

// SetState mueve un despliegue: en_curso, correcto, fallido o cancelado. Lo que da o niega el visto bueno va por Decide.
func (s *Service) SetState(ctx context.Context, p store.Project, who Who, id uuid.UUID, to, note, logURL string) (Deployment, error) {
	from, ok := advance[to]
	if !ok {
		return Deployment{}, atField(invalidB(textos.EntregaBEstadoMalo), badState)
	}
	note, logURL = strings.TrimSpace(note), strings.TrimSpace(logURL)
	if utf8.RuneCountInString(note) > MaxText {
		return Deployment{}, atField(invalidEntregaA(func(ctx context.Context) string { return textos.EntregaBNotaMax.T(ctx, MaxText) }), badNote)
	}
	if err := checkURL(logURL, textos.EntregaBEnlaceRegistro); err != nil {
		return Deployment{}, atField(err, badLogURL)
	}
	d, err := s.Get(ctx, p, id)
	if err != nil {
		return Deployment{}, err
	}
	envs, err := s.envsByID(ctx, p)
	if err != nil {
		return Deployment{}, err
	}
	env := envs[d.envID]
	// Cancelar lo puede además quien ajusta el proyecto: sirve para quitar un pedido atascado de un entorno de otras personas.
	if denied := s.canDeploy(ctx, p, env, who); denied != nil && !(to == StateCancelled && who.Actor.Token.ReachesEnvironment(env.Name) && s.CanConfigure(ctx, who.Actor, p)) {
		return Deployment{}, denied
	}
	if to != StateCancelled {
		if env.Removed {
			return Deployment{}, conflictB(textos.EntregaBEntornoYaNo)
		}
		if d.State == StateRequested {
			return Deployment{}, conflictB(textos.EntregaBEsperaVisto)
		}
		// Un entorno que ahora pide visto bueno no deja empezar lo que se autorizó sin él. Lo ya empezado se cierra.
		if env.NeedsApproval && d.State == StateAuthorized && d.DecidedAt.IsZero() {
			return Deployment{}, conflictEntregaA(func(ctx context.Context) string { return textos.EntregaBAhoraPideVisto.T(ctx, env.Name) })
		}
	}
	// Lo autorizado no empieza mientras le toque esperar.
	if d.State == StateAuthorized && (to == StateRunning || to == StateOK) {
		h, err := s.Holding(ctx, p, env, d)
		if err != nil {
			return Deployment{}, err
		}
		if h != nil {
			return Deployment{}, textos.EntregaAConFrase(&Error{Kind: KindConflict, Code: "waiting", Msg: h.Reason}, h.ReasonIn)
		}
	}
	// Entre pedirlo y ejecutarlo se pudo poner algo más nuevo: se vuelve a mirar al empezar.
	var check func(q *store.Queries, arg *store.AdvanceDeploymentParams) error
	starting := d.State == StateAuthorized && (to == StateRunning || to == StateOK)
	if before := d; starting && (!withSession(who) || env.OneAtATime) {
		check = func(q *store.Queries, _ *store.AdvanceDeploymentParams) error {
			d := before
			if env.OneAtATime && waits(d) && d.SkippedBy == "" {
				// Con el cerrojo: dos que empiezan a la vez no se cuelan.
				open, err := q.ListOpenDeployments(ctx, p.ID)
				if err != nil {
					return err
				}
				if tx := running(open, env.ID, d.ID); tx != 0 {
					f := textos.EntregaAFrase(func(ctx context.Context) string { return textos.EntregaBEnCursoEspera.T(ctx, env.Name, tx) })
					return textos.EntregaAConFrase(&Error{Kind: KindConflict, Code: "waiting", Msg: f.ES()}, f)
				}
			}
			if withSession(who) {
				return nil
			}
			floor, err := floorOf(ctx, q, p, env.Name)
			if err != nil {
				return err
			}
			if d.Tx < floor && !covered(d.replaces, floor) {
				return staleRetreat(env.Name, d.Tx, floor)
			}
			return nil
		}
	}
	d, err = s.move(ctx, p, who, env, store.AdvanceDeploymentParams{State: to, LogUrl: logURL, OutcomeNote: note, ProjectID: p.ID, ID: id, FromStates: from}, "", note, check)
	if err != nil {
		return Deployment{}, err
	}
	s.emit(ctx, p, d, ActionStatus, who)
	if to == StateFailed {
		s.rollbackFailed(ctx, p, env, d)
	}
	return d, nil
}

// move cambia el estado y apunta el evento, todo o nada.
func (s *Service) move(ctx context.Context, p store.Project, who Who, env Environment, arg store.AdvanceDeploymentParams, kind, note string,
	check func(q *store.Queries, arg *store.AdvanceDeploymentParams) error) (Deployment, error) {
	var row store.Deployment
	err := s.inTx(ctx, func(q *store.Queries) error {
		var err error
		if check != nil {
			if err = q.LockEnvironments(ctx, p.ID); err != nil {
				return err
			}
			if err = check(q, &arg); err != nil {
				return err
			}
		}
		row, err = q.AdvanceDeployment(ctx, arg)
		if errors.Is(err, pgx.ErrNoRows) {
			return conflictEntregaA(func(ctx context.Context) string { return textos.EntregaBYaNoPasa.T(ctx, arg.State) })
		} else if err != nil {
			return err
		}
		return insertEvent(ctx, q, row, who, kind, note)
	})
	if err != nil {
		return Deployment{}, err
	}
	return deploymentOf(row, env), nil
}

// ErrApproveOnWeb: dar o negar el visto bueno es un acto de una persona en la web. Ningún token, tampoco el personal: un
// agente que lo use aprobaría en nombre de quien no pidió nada.
var ErrApproveOnWeb = textos.EntregaAConTexto(&Error{Kind: KindForbidden, Code: "approve_on_web", Msg: textos.EntregaBVistoEnWeb.En(idioma.ES)}, textos.EntregaBVistoEnWeb)

// MayApprove dice si who puede dar o negar el visto bueno a ese despliegue: una persona con su sesión web y permiso de
// aprobar que no lo pidió ni responde del agente que lo pidió. En lo que jighub pide solo, y donde el entorno lo ponga, tampoco
// quien escribió lo que entra. Nil es que puede.
func (s *Service) MayApprove(ctx context.Context, p store.Project, who Who, d Deployment) error {
	if who.Actor.Token != nil {
		return ErrApproveOnWeb
	}
	if p.ArchivedAt.Valid {
		return errArchived
	}
	if !who.Actor.IsHuman() {
		return forbiddenB(textos.EntregaBVistoPersona)
	}
	if !s.CanView(ctx, who.Actor, p) || !s.authz.Can(ctx, who.Actor, authz.ProjectApprove, authz.ProjectRes(p)) {
		return forbiddenB(textos.EntregaBNoPuedesAprobar)
	}
	own := textos.EntregaAConTexto(&Error{Kind: KindForbidden, Code: "own_change", Msg: textos.EntregaBVistoPropio.En(idioma.ES)}, textos.EntregaBVistoPropio)
	if slices.Contains(d.responsible, who.Actor.ID) || (d.RequestedByID != nil && *d.RequestedByID == who.Actor.ID) {
		return own
	}
	// Solo mientras espera vistos buenos: ya decidido, el no es que no está pendiente.
	if d.State == StateRequested && slices.Contains(d.approvedBy, who.Actor.ID) {
		return textos.EntregaAConTexto(&Error{Kind: KindForbidden, Code: "already_approved", Msg: textos.EntregaBYaDisteVisto.En(idioma.ES)}, textos.EntregaBYaDisteVisto)
	}
	// Quién responde del agente puede haber cambiado desde que se pidió.
	if d.Agent && d.RequestedByID != nil {
		u, err := s.q.GetUser(ctx, *d.RequestedByID)
		if err != nil {
			return err
		}
		if u.ResponsibleUserID != nil && *u.ResponsibleUserID == who.Actor.ID {
			return own
		}
	}
	envs, err := s.envsByID(ctx, p)
	if err != nil {
		return err
	}
	env := envs[d.envID]
	if env.ChosenApprovers() {
		ok, err := s.chosen(ctx, env, who.Actor.ID)
		if err != nil {
			return err
		}
		if !ok {
			f := textos.EntregaAFrase(func(ctx context.Context) string { return textos.EntregaBSoloAprueban.T(ctx, env.Name) })
			return textos.EntregaAConFrase(&Error{Kind: KindForbidden, Code: "not_an_approver", Msg: f.ES()}, f)
		}
	}
	// Si nadie lo pidió, la parte la tienen quienes escribieron lo que entra; si lo pidió una persona, solo donde el entorno lo pone.
	if d.Automatic() || env.AuthorsExcluded {
		wrote, err := WroteIncoming(ctx, s.q, p, d.envID, d.Tx, who.Actor)
		if err != nil {
			return err // ante la duda, no se decide
		}
		if wrote {
			return textos.EntregaAConTexto(&Error{Kind: KindForbidden, Code: "own_change", Msg: textos.EntregaBCambiosTuyos.En(idioma.ES)}, textos.EntregaBCambiosTuyos)
		}
	}
	return nil
}

// Decide da (approve) o niega el visto bueno a un despliegue pedido. Si es anterior a lo puesto, seen es el @N puesto que
// quien aprueba vio que se retiraba; si ya es otro, no vale.
func (s *Service) Decide(ctx context.Context, p store.Project, who Who, id uuid.UUID, approve bool, note string, seen uint64) (Deployment, error) {
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > MaxText {
		return Deployment{}, atField(invalidEntregaA(func(ctx context.Context) string { return textos.EntregaBNotaMax.T(ctx, MaxText) }), badNote)
	}
	d, err := s.Get(ctx, p, id)
	if err != nil {
		return Deployment{}, err
	}
	if err := s.MayApprove(ctx, p, who, d); err != nil {
		return Deployment{}, err
	}
	envs, err := s.envsByID(ctx, p)
	if err != nil {
		return Deployment{}, err
	}
	env := envs[d.envID]
	if !approve {
		decider := who.Actor.ID
		arg := store.AdvanceDeploymentParams{State: StateRejected, OutcomeNote: note, DecidedByID: &decider, DecidedBy: who.Actor.Handle, ProjectID: p.ID, ID: id, FromStates: []string{StateRequested}}
		if d, err = s.move(ctx, p, who, env, arg, DecisionReject, note, nil); err != nil {
			return Deployment{}, err
		}
		s.record(ctx, p, who, audit.DeploymentRejected, id, map[string]any{"deployment": id.String(), "environment": env.Name, "tx": d.Tx})
		s.emit(ctx, p, d, ActionRejected, who)
		return d, nil
	}
	required, tx := env.Required(), d.Tx
	var row store.Deployment
	// Cada visto bueno va con el cerrojo del proyecto: dos a la vez no dejan el pedido con todos y sin autorizar.
	err = s.inTx(ctx, func(q *store.Queries) error {
		if err := q.LockEnvironments(ctx, p.ID); err != nil {
			return err
		}
		floor, err := floorOf(ctx, q, p, env.Name)
		if err != nil {
			return err
		}
		var replaces *int64
		if tx < floor { // cada persona que aprueba tiene que haber visto lo que se retira
			if seen != floor {
				return seenRetreat(env.Name, floor, tx)
			}
			f := int64(floor)
			replaces = &f
		}
		row, err = q.AddDeploymentApproval(ctx, store.AddDeploymentApprovalParams{UserID: who.Actor.ID, ProjectID: p.ID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return conflictB(textos.EntregaBPedidoYaNoTuyo)
		} else if err != nil {
			return err
		}
		said := note
		if required > 1 {
			said = strings.TrimSpace(fmt.Sprintf("Visto bueno %d de %d. %s", len(row.ApprovedByIds), required, note)) // idioma: no (se guarda con el despliegue)
		}
		if len(row.ApprovedByIds) >= required {
			decider := who.Actor.ID
			row, err = q.AdvanceDeployment(ctx, store.AdvanceDeploymentParams{State: StateAuthorized, DecidedByID: &decider, DecidedBy: who.Actor.Handle,
				ReplacesTx: replaces, ProjectID: p.ID, ID: id, FromStates: []string{StateRequested}})
			if errors.Is(err, pgx.ErrNoRows) {
				return conflictB(textos.EntregaBPedidoYaNo)
			} else if err != nil {
				return err
			}
		}
		return insertEvent(ctx, q, row, who, DecisionApprove, said)
	})
	if err != nil {
		return Deployment{}, err
	}
	d = deploymentOf(row, env)
	s.record(ctx, p, who, audit.DeploymentApproved, id, map[string]any{"deployment": id.String(), "environment": env.Name, "tx": d.Tx, "vistos_buenos": d.Approvals, "de": required})
	if d.State == StateRequested {
		s.emit(ctx, p, d, ActionApproval, who)
		return d, nil
	}
	d = s.hold(ctx, p, env, d)
	s.emit(ctx, p, d, ActionAuthorized, who)
	return d, nil
}

func (s *Service) emit(ctx context.Context, p store.Project, d Deployment, action string, who Who) {
	if s.OnEvent != nil {
		s.OnEvent(ctx, p, d, action, who)
	}
}

// ---------- qué hay en cada sitio ----------

func (s *Service) current(ctx context.Context, p store.Project) (map[uuid.UUID]store.Deployment, error) {
	rows, err := s.q.CurrentDeployments(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]store.Deployment, len(rows))
	for _, r := range rows {
		out[r.EnvironmentID] = r
	}
	return out, nil
}

// EnvStatus es un entorno con lo que tiene y lo que le falta.
type EnvStatus struct {
	Environment
	Current    *Deployment // nil: todavía sin ningún despliegue correcto
	Behind     int64       // cambios entre lo desplegado y la punta
	Previous   string      // el entorno anterior en el orden, si lo hay y tiene algo
	PreviousTx uint64
	BehindPrev int64 // cambios que el anterior tiene y este no
	AheadPrev  int64 // cambios que este tiene y el anterior no
	Open       []Deployment
	Failed     *Deployment // el último intento, si falló: no cambia Current
	RevertTx   uint64      // el @N correcto anterior al que se puede volver; 0 si no hay o ya está pedido
}

func (s *Service) count(ctx context.Context, p store.Project, from, to uint64) (int64, error) {
	if to <= from {
		return 0, nil
	}
	return s.q.CountTrunkRange(ctx, store.CountTrunkRangeParams{ProjectID: p.ID, Tx: int64(from), Tx_2: int64(to)})
}

// Summary es lo que de Overview se dice fuera de Entornos: cada entorno con lo desplegado, cuánto va detrás de la punta y si el
// último intento falló, sin quién despliega ni aprueba ni lo abierto. Son dos idas a la base, sean cuantos sean los entornos.
func (s *Service) Summary(ctx context.Context, p store.Project, tip uint64) ([]EnvStatus, error) {
	var envs []store.Environment
	var current map[uuid.UUID]store.Deployment
	var last []store.Deployment
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { envs, err = s.q.ListEnvironments(ctx, p.ID); return },
		func(ctx context.Context) (err error) { current, err = s.current(ctx, p); return },
		func(ctx context.Context) (err error) { last, err = s.q.LastAttempts(ctx, p.ID); return },
	); err != nil {
		return nil, err
	}
	out := make([]EnvStatus, len(envs))
	var behind []func(context.Context) error
	for i, row := range envs {
		env := envOf(row)
		out[i] = EnvStatus{Environment: env}
		for _, r := range last {
			if r.EnvironmentID == env.ID && r.State == StateFailed {
				d := deploymentOf(r, env)
				out[i].Failed = &d
			}
		}
		if r, ok := current[env.ID]; ok {
			d := deploymentOf(r, env)
			out[i].Current = &d
			behind = append(behind, func(ctx context.Context) (err error) { out[i].Behind, err = s.count(ctx, p, d.Tx, tip); return })
		}
	}
	if err := db.Juntas(ctx, behind...); err != nil {
		return nil, err
	}
	return out, nil
}

// Overview es qué hay en cada entorno frente a la punta (tip) y frente al anterior.
func (s *Service) Overview(ctx context.Context, p store.Project, tip uint64) ([]EnvStatus, error) {
	envs, err := s.Environments(ctx, p)
	if err != nil {
		return nil, err
	}
	current, err := s.current(ctx, p)
	if err != nil {
		return nil, err
	}
	open, err := s.q.ListOpenDeployments(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	last, err := s.q.LastAttempts(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make([]EnvStatus, 0, len(envs))
	for i, env := range envs {
		st := EnvStatus{Environment: env}
		for _, r := range open {
			if r.EnvironmentID == env.ID {
				st.Open = append(st.Open, deploymentOf(r, env))
			}
		}
		for _, r := range last {
			if r.EnvironmentID == env.ID && r.State == StateFailed {
				d := deploymentOf(r, env)
				st.Failed = &d
			}
		}
		if r, ok := current[env.ID]; ok {
			d := deploymentOf(r, env)
			st.Current = &d
			if st.Behind, err = s.count(ctx, p, d.Tx, tip); err != nil {
				return nil, err
			}
			if prev, err := s.q.PreviousGoodDeployment(ctx, store.PreviousGoodDeploymentParams{ProjectID: p.ID, EnvironmentID: env.ID, Below: r.Tx}); err == nil {
				// Con un pedido abierto de ese @N, pedir la vuelta solo daría conflicto.
				if !slices.ContainsFunc(st.Open, func(o Deployment) bool { return o.Tx == uint64(prev.Tx) }) {
					st.RevertTx = uint64(prev.Tx)
				}
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
		}
		if i > 0 {
			if prev, ok := current[envs[i-1].ID]; ok && st.Current != nil {
				st.Previous, st.PreviousTx = envs[i-1].Name, uint64(prev.Tx)
				if st.BehindPrev, err = s.count(ctx, p, st.Current.Tx, st.PreviousTx); err != nil {
					return nil, err
				}
				if st.AheadPrev, err = s.count(ctx, p, st.PreviousTx, st.Current.Tx); err != nil {
					return nil, err
				}
			}
		}
		out = append(out, st)
	}
	return out, nil
}

// Change es un cambio del tronco que falta en un entorno.
type Change struct {
	Tx         uint64
	Motive     string
	Agent      string
	Revert     bool   // es la reversión de otro
	RevertedBy uint64 // el @N que lo tiene deshecho hoy en el tronco; 0 si sigue en pie
}

// undone son los cambios que quedan deshechos contando solo las reversiones hasta el @N upTo, cada uno con la que lo deshace.
// Revertir una reversión devuelve el cambio. reverts va de la más nueva a la más vieja.
func undone(reverts []store.RevertsFromRow, upTo uint64) map[uint64]uint64 {
	out := map[uint64]uint64{}
	for _, r := range reverts {
		if r.OfTx == nil || uint64(r.Tx) > upTo || out[uint64(r.Tx)] != 0 {
			continue
		}
		if of := uint64(*r.OfTx); out[of] == 0 {
			out[of] = uint64(r.Tx)
		}
	}
	return out
}

// Effective dice, de las reversiones del tronco (RevertsFrom, la más nueva primero), cuáles están en pie: by es @N → la
// reversión que hoy lo tiene deshecho, y restored, los @N que tuvieron reversiones y quedaron todas deshechas (se revirtió la
// reversión). Lo que jig cuenta en `reverted_by` es la primera reversión, esté o no revertida.
func Effective(reverts []store.RevertsFromRow) (by map[uint64]uint64, restored map[uint64]bool) {
	by, restored = undone(reverts, math.MaxInt64), map[uint64]bool{}
	for _, r := range reverts {
		if r.OfTx != nil && by[uint64(*r.OfTx)] == 0 {
			restored[uint64(*r.OfTx)] = true
		}
	}
	return by, restored
}

// Current es el @N que hoy tiene deshecho a tx; 0 si está en pie. said es lo que dice jig y vale mientras el índice no tenga
// ninguna reversión de tx. reverts son las de tx en adelante.
func Current(reverts []store.RevertsFromRow, tx, said uint64) uint64 {
	by, restored := Effective(reverts)
	if by[tx] != 0 {
		return by[tx]
	}
	if restored[tx] {
		return 0
	}
	return said
}

// sign pone de autor, en lo unido desde una propuesta, a quien la propuso.
func (s *Service) sign(ctx context.Context, p store.Project, list []Change) {
	autoria.Firmar(ctx, s.q, p.ID, list, func(c *Change) uint64 { return c.Tx }, func(c *Change, f autoria.Firma) { c.Agent = f.Autor })
}

// Changes son los cambios de (from, to], el más nuevo primero y PageSize como mucho; total es cuántos hay.
func (s *Service) Changes(ctx context.Context, p store.Project, from, to uint64) (out []Change, total int64, err error) {
	if to <= from {
		return nil, 0, nil
	}
	rows, err := s.q.ListTrunkBetween(ctx, store.ListTrunkBetweenParams{ProjectID: p.ID, Tx: int64(from), Tx_2: int64(to), Limit: PageSize})
	if err != nil {
		return nil, 0, err
	}
	if total, err = s.count(ctx, p, from, to); err != nil {
		return nil, 0, err
	}
	reverts, err := s.q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: p.ID, Since: int64(from) + 1})
	if err != nil {
		return nil, 0, err
	}
	reverted := undone(reverts, math.MaxInt64)
	for _, r := range rows {
		out = append(out, Change{Tx: uint64(r.Tx), Motive: mensaje.Titulo(r.Motive), Agent: r.Agent, Revert: r.Kind == "revert", RevertedBy: reverted[uint64(r.Tx)]})
	}
	s.sign(ctx, p, out)
	return out, total, nil
}

// Presence dice que un cambio está (o estuvo y se deshizo) en un entorno.
type Presence struct {
	Environment string
	Reverted    bool // lo desplegado allí ya incluye la reversión
	StillOn     bool // revertido en el tronco, pero lo desplegado allí es anterior: sigue puesto
}

// Where son los entornos que tienen el cambio tx: su @N desplegado es mayor o igual.
func (s *Service) Where(ctx context.Context, p store.Project, tx uint64) ([]Presence, error) {
	rows, err := s.q.ListEnvironments(ctx, p.ID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	current, err := s.current(ctx, p)
	if err != nil {
		return nil, err
	}
	reverts, err := s.q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: p.ID, Since: int64(tx)})
	if err != nil {
		return nil, err
	}
	inTrunk := undone(reverts, math.MaxInt64)[tx] != 0
	var out []Presence
	for _, env := range rows {
		d, ok := current[env.ID]
		if !ok || uint64(d.Tx) < tx {
			continue
		}
		here := undone(reverts, uint64(d.Tx))[tx] != 0
		out = append(out, Presence{Environment: env.Name, Reverted: here, StillOn: !here && inTrunk})
	}
	return out, nil
}
