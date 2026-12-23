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
	"jighub/internal/db"
	"jighub/internal/store"
)

// Topes.
const (
	MaxEnvironments = 10
	MaxPerDay       = 500 // despliegues por proyecto en 24 horas
	PageSize        = 50
	MaxText         = 500 // nota, dirección y enlace al registro
	MaxDeployers    = 20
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
}

func (e *Error) Error() string { return e.Msg }

func invalid(format string, a ...any) error {
	return &Error{Kind: KindInvalid, Code: "invalid", Msg: fmt.Sprintf(format, a...)}
}
func forbidden(msg string) error { return &Error{Kind: KindForbidden, Code: "forbidden", Msg: msg} }
func conflict(format string, a ...any) error {
	return &Error{Kind: KindConflict, Code: "conflict", Msg: fmt.Sprintf(format, a...)}
}
func notFound(msg string) error { return &Error{Kind: KindNotFound, Code: "not_found", Msg: msg} }

var errArchived = &Error{Kind: KindConflict, Code: "archived", Msg: "El proyecto está archivado: es de solo lectura."}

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
	Removed       bool
}

// Protected dice si el entorno pone alguna condición además del permiso de desplegar.
func (e Environment) Protected() bool { return e.PeopleOnly || e.NeedsApproval || e.VerifiedOnly }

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

	envID       uuid.UUID
	responsible []uuid.UUID
}

// Responsible son las cuentas que no pueden dar el visto bueno a este despliegue: quien lo pidió y quienes responden de él.
func (d Deployment) Responsible() []uuid.UUID { return slices.Clone(d.responsible) }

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
	// Verified da el último @N del tronco principal que la verificación pasó (0: ninguno). Sin él, un entorno que solo
	// admite verificados no admite nada.
	Verified func(ctx context.Context, p store.Project) (uint64, error)
	// ByVerifier dice si la reversión revertTx la hizo el verificador (y no una persona).
	ByVerifier func(ctx context.Context, p store.Project, revertTx uint64) bool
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
		return forbidden("No tienes permiso para desplegar en este proyecto.")
	}
	if !env.PeopleOnly {
		return nil
	}
	if who.Actor.IsHuman() {
		ok, err := s.q.IsDeployer(ctx, store.IsDeployerParams{ProjectID: p.ID, EnvironmentID: env.ID, UserID: who.Actor.ID})
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
	}
	return forbidden("En " + env.Name + " solo despliegan las personas elegidas.")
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
	return Environment{ID: r.ID, Name: r.Name, URL: r.Url, Position: int(r.Position), PeopleOnly: r.PeopleOnly, NeedsApproval: r.NeedsApproval, VerifiedOnly: r.VerifiedOnly, Removed: r.RemovedAt.Valid}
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
		return Environment{}, notFound("No hay ningún entorno con ese nombre.")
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
	Deployers     []string // nombres de usuario; solo cuentan con PeopleOnly
	VerifiedOnly  bool
}

// checkURL admite vacío o una dirección http(s) sin credenciales: jighub no guarda secretos de despliegue.
func checkURL(raw, what string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || utf8.RuneCountInString(raw) > MaxText || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, " \t\r\n") {
		return invalid("%s tiene que ser una dirección http o https, sin usuario ni contraseña y de %d caracteres como mucho.", what, MaxText)
	}
	return nil
}

func (s *Service) deployers(ctx context.Context, p store.Project, handles []string) ([]uuid.UUID, error) {
	var out []uuid.UUID
	for _, h := range handles {
		h = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(h), "@"))
		if h == "" {
			continue
		}
		u, err := s.q.GetUserByHandleLower(ctx, h)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		// El mismo texto si no existe y si no puede: no se averigua quién tiene cuenta.
		if err != nil || u.Kind == "agent" || !s.CanView(ctx, authz.ActorOf(u), p) || !s.authz.Can(ctx, authz.ActorOf(u), authz.ProjectDeploy, authz.ProjectRes(p)) {
			return nil, invalid("%s no es una persona que pueda desplegar en este proyecto.", h)
		}
		if !slices.Contains(out, u.ID) {
			out = append(out, u.ID)
		}
	}
	if len(out) == 0 {
		return nil, invalid("Elige al menos una persona, o deja que despliegue quien puede entrar cambios.")
	}
	if len(out) > MaxDeployers {
		return nil, invalid("Como mucho %d personas por entorno.", MaxDeployers)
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
		return Environment{}, false, forbidden("Configurar entornos pide permiso para ajustar el proyecto.")
	}
	in.Name, in.URL = strings.ToLower(strings.TrimSpace(in.Name)), strings.TrimSpace(in.URL)
	if !nameRe.MatchString(in.Name) {
		return Environment{}, false, invalid("El nombre lleva de 1 a 40 letras minúsculas sin acentos, números o guiones, y no empieza ni acaba en guion.")
	}
	if err := checkURL(in.URL, "La dirección del entorno"); err != nil {
		return Environment{}, false, err
	}
	if in.Position < 0 || in.Position > 999 {
		return Environment{}, false, invalid("El orden va de 0 a 999.")
	}
	var ids []uuid.UUID
	if in.PeopleOnly {
		var err error
		if ids, err = s.deployers(ctx, p, in.Deployers); err != nil {
			return Environment{}, false, err
		}
	}
	var row store.Environment
	created := false
	err := s.inTx(ctx, func(q *store.Queries) error {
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
				return &Error{Kind: KindConflict, Code: "limit", Msg: fmt.Sprintf("Un proyecto tiene como mucho %d entornos.", MaxEnvironments)}
			}
			created = true
			row, err = q.InsertEnvironment(ctx, store.InsertEnvironmentParams{ProjectID: p.ID, Name: in.Name, Url: in.URL, Position: int32(in.Position), PeopleOnly: in.PeopleOnly, NeedsApproval: in.NeedsApproval, VerifiedOnly: in.VerifiedOnly})
			if err != nil {
				return err
			}
		case err != nil:
			return err
		default:
			row, err = q.UpdateEnvironment(ctx, store.UpdateEnvironmentParams{ProjectID: p.ID, ID: cur.ID, Url: in.URL, Position: int32(in.Position), PeopleOnly: in.PeopleOnly, NeedsApproval: in.NeedsApproval, VerifiedOnly: in.VerifiedOnly})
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
	who2 := make([]string, 0, len(envs[0].Deployers))
	for _, d := range envs[0].Deployers {
		who2 = append(who2, d.Handle)
	}
	s.record(ctx, p, who, audit.EnvironmentSaved, row.ID, map[string]any{"name": row.Name, "created": created, "people_only": row.PeopleOnly, "needs_approval": row.NeedsApproval, "verified_only": row.VerifiedOnly, "deployers": who2})
	return envs[0], created, nil
}

// RemoveEnvironment quita el entorno: su historial se queda y lo que estuviera abierto queda cancelado.
func (s *Service) RemoveEnvironment(ctx context.Context, p store.Project, who Who, name string) error {
	if p.ArchivedAt.Valid {
		return errArchived
	}
	if !s.CanConfigure(ctx, who.Actor, p) {
		return forbidden("Configurar entornos pide permiso para ajustar el proyecto.")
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
			return notFound("Ese entorno ya no está.")
		}
		if cancelled, err = q.CancelEnvironmentDeployments(ctx, store.CancelEnvironmentDeploymentsParams{ProjectID: p.ID, EnvironmentID: env.ID}); err != nil {
			return err
		}
		for _, d := range cancelled {
			if err := insertEvent(ctx, q, d, who, "El entorno se quitó."); err != nil {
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
		StartedAt: at(r.StartedAt), FinishedAt: at(r.FinishedAt), envID: r.EnvironmentID, responsible: r.ResponsibleIds}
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
		return Deployment{}, notFound("No hay ningún despliegue con ese identificador.")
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
			return nil, nil, invalid("Ese punto del historial no existe.")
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
}

func insertEvent(ctx context.Context, q *store.Queries, d store.Deployment, who Who, note string) error {
	id := who.Actor.ID
	return q.InsertDeploymentEvent(ctx, store.InsertDeploymentEventParams{DeploymentID: d.ID, ProjectID: d.ProjectID, State: d.State,
		ActorID: &id, Actor: who.Actor.Handle, TokenName: who.TokenName, Note: note})
}

// responsible son las cuentas que no pueden dar el visto bueno a lo que pide who: ella misma y, si es un agente, quien
// responde por él y quien le tenía dada una credencial al pedirlo (la misma atribución que internal/approvals). Quien emitió
// el token tampoco.
func (s *Service) responsible(ctx context.Context, who Who) ([]uuid.UUID, error) {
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
	in.LogURL, in.Note = strings.TrimSpace(in.LogURL), strings.TrimSpace(in.Note)
	if err := checkURL(in.LogURL, "El enlace al registro"); err != nil {
		return Deployment{}, err
	}
	if utf8.RuneCountInString(in.Note) > MaxText {
		return Deployment{}, invalid("La nota admite %d caracteres como mucho.", MaxText)
	}
	if in.Tx == 0 || in.Tx > 1<<62 {
		return Deployment{}, invalid("Indica el @N del tronco que se despliega.")
	}
	if _, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(in.Tx)}); errors.Is(err, pgx.ErrNoRows) {
		return Deployment{}, invalid("@%d no está en el tronco principal.", in.Tx)
	} else if err != nil {
		return Deployment{}, err
	}
	// Una vuelta atrás va a lo que ya estuvo puesto: no se le vuelve a pedir.
	if env.VerifiedOnly && !in.Rollback {
		if err := s.checkVerified(ctx, p, env.Name, in.Tx); err != nil {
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
	err = s.inTx(ctx, func(q *store.Queries) error {
		if err := q.LockEnvironments(ctx, p.ID); err != nil {
			return err
		}
		// Se vuelve a leer con el cerrojo: quitarlo o protegerlo a la vez no se cuela.
		cur, err := q.GetEnvironment(ctx, store.GetEnvironmentParams{ProjectID: p.ID, Name: env.Name})
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("Ese entorno ya no está.")
		} else if err != nil {
			return err
		}
		if cur.ID != env.ID || cur.NeedsApproval != env.NeedsApproval || cur.PeopleOnly != env.PeopleOnly || cur.VerifiedOnly != env.VerifiedOnly {
			return conflict("El entorno cambió mientras se apuntaba; vuelve a intentarlo.")
		}
		n, err := q.CountDeploymentsSince(ctx, store.CountDeploymentsSinceParams{ProjectID: p.ID, Since: pgtype.Timestamptz{Time: s.now().Add(-24 * time.Hour), Valid: true}})
		if err != nil {
			return err
		}
		if n >= MaxPerDay {
			return &Error{Kind: KindRate, Code: "rate_limited", Msg: fmt.Sprintf("Se llegó al tope de %d despliegues por día en este proyecto.", MaxPerDay)}
		}
		if in.Rollback {
			open, err := q.ListOpenDeployments(ctx, p.ID)
			if err != nil {
				return err
			}
			for _, d := range open {
				if d.EnvironmentID == env.ID && d.Tx == int64(in.Tx) {
					return conflict("Ya hay un pedido abierto de @%d para %s.", in.Tx, env.Name)
				}
			}
		}
		id := who.Actor.ID
		row, err = q.InsertDeployment(ctx, store.InsertDeploymentParams{ProjectID: p.ID, EnvironmentID: env.ID, Tx: int64(in.Tx), State: state,
			Rollback: in.Rollback, LogUrl: in.LogURL, Note: in.Note, RequestedByID: &id, RequestedBy: who.Actor.Handle,
			RequestedAgent: !who.Actor.IsHuman(), TokenName: who.TokenName, ResponsibleIds: responsible})
		if err != nil {
			return err
		}
		return insertEvent(ctx, q, row, who, "")
	})
	if err != nil {
		return Deployment{}, err
	}
	d := deploymentOf(row, env)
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
		return Deployment{}, conflict("Todavía no hay ningún despliegue correcto en %s.", env.Name)
	}
	prev, err := s.q.PreviousGoodDeployment(ctx, store.PreviousGoodDeploymentParams{ProjectID: p.ID, EnvironmentID: env.ID, Below: cur.Tx})
	if errors.Is(err, pgx.ErrNoRows) {
		return Deployment{}, conflict("No hay un @N anterior a @%d que haya estado en %s.", cur.Tx, env.Name)
	} else if err != nil {
		return Deployment{}, err
	}
	return s.Request(ctx, p, who, Request{Environment: env.Name, Tx: uint64(prev.Tx), Rollback: true, Note: fmt.Sprintf("Volver de @%d a @%d.", cur.Tx, prev.Tx)})
}

// SetState mueve un despliegue: en_curso, correcto, fallido o cancelado. Lo que da o niega el visto bueno va por Decide.
func (s *Service) SetState(ctx context.Context, p store.Project, who Who, id uuid.UUID, to, note, logURL string) (Deployment, error) {
	from, ok := advance[to]
	if !ok {
		return Deployment{}, invalid("El estado puede ser en_curso, correcto, fallido o cancelado.")
	}
	note, logURL = strings.TrimSpace(note), strings.TrimSpace(logURL)
	if utf8.RuneCountInString(note) > MaxText {
		return Deployment{}, invalid("La nota admite %d caracteres como mucho.", MaxText)
	}
	if err := checkURL(logURL, "El enlace al registro"); err != nil {
		return Deployment{}, err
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
	if denied := s.canDeploy(ctx, p, env, who); denied != nil && !(to == StateCancelled && s.CanConfigure(ctx, who.Actor, p)) {
		return Deployment{}, denied
	}
	if to != StateCancelled {
		if env.Removed {
			return Deployment{}, conflict("Ese entorno ya no está.")
		}
		if d.State == StateRequested {
			return Deployment{}, conflict("Este despliegue espera visto bueno.")
		}
		// Un entorno que ahora pide visto bueno no deja empezar lo que se autorizó sin él. Lo ya empezado se cierra.
		if env.NeedsApproval && d.State == StateAuthorized && d.DecidedAt.IsZero() {
			return Deployment{}, conflict("%s pide ahora visto bueno y este pedido no lo tiene: cancélalo y vuelve a pedirlo.", env.Name)
		}
	}
	d, err = s.move(ctx, p, who, env, store.AdvanceDeploymentParams{State: to, LogUrl: logURL, OutcomeNote: note, ProjectID: p.ID, ID: id, FromStates: from}, note)
	if err != nil {
		return Deployment{}, err
	}
	s.emit(ctx, p, d, ActionStatus, who)
	return d, nil
}

// move cambia el estado y apunta el evento, todo o nada.
func (s *Service) move(ctx context.Context, p store.Project, who Who, env Environment, arg store.AdvanceDeploymentParams, note string) (Deployment, error) {
	var row store.Deployment
	err := s.inTx(ctx, func(q *store.Queries) error {
		var err error
		row, err = q.AdvanceDeployment(ctx, arg)
		if errors.Is(err, pgx.ErrNoRows) {
			return conflict("El despliegue ya no está en un estado desde el que se pueda pasar a %s.", arg.State)
		} else if err != nil {
			return err
		}
		return insertEvent(ctx, q, row, who, note)
	})
	if err != nil {
		return Deployment{}, err
	}
	return deploymentOf(row, env), nil
}

// MayApprove dice si who puede dar o negar el visto bueno a ese despliegue: una persona con permiso de aprobar que no lo
// pidió ni responde del agente que lo pidió. Nil es que puede.
func (s *Service) MayApprove(ctx context.Context, p store.Project, who Who, d Deployment) error {
	if p.ArchivedAt.Valid {
		return errArchived
	}
	if !who.Actor.IsHuman() {
		return forbidden("El visto bueno lo da una persona, no un agente.")
	}
	if !s.CanView(ctx, who.Actor, p) || !s.authz.Can(ctx, who.Actor, authz.ProjectApprove, authz.ProjectRes(p)) {
		return forbidden("No tienes permiso para aprobar en este proyecto.")
	}
	own := &Error{Kind: KindForbidden, Code: "own_change", Msg: "No puedes dar el visto bueno a lo que pediste tú o un agente del que respondes."}
	if slices.Contains(d.responsible, who.Actor.ID) || (d.RequestedByID != nil && *d.RequestedByID == who.Actor.ID) {
		return own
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
	return nil
}

// Decide da (approve) o niega el visto bueno a un despliegue pedido.
func (s *Service) Decide(ctx context.Context, p store.Project, who Who, id uuid.UUID, approve bool, note string) (Deployment, error) {
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > MaxText {
		return Deployment{}, invalid("La nota admite %d caracteres como mucho.", MaxText)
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
	to, action, record := StateAuthorized, ActionAuthorized, audit.DeploymentApproved
	if !approve {
		to, action, record = StateRejected, ActionRejected, audit.DeploymentRejected
	}
	decider := who.Actor.ID
	arg := store.AdvanceDeploymentParams{State: to, OutcomeNote: "", DecidedByID: &decider, DecidedBy: who.Actor.Handle, ProjectID: p.ID, ID: id, FromStates: []string{StateRequested}}
	if !approve {
		arg.OutcomeNote = note
	}
	d, err = s.move(ctx, p, who, env, arg, note)
	if err != nil {
		return Deployment{}, err
	}
	s.record(ctx, p, who, record, id, map[string]any{"deployment": id.String(), "environment": env.Name, "tx": d.Tx})
	s.emit(ctx, p, d, action, who)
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
		out = append(out, Change{Tx: uint64(r.Tx), Motive: r.Motive, Agent: r.Agent, Revert: r.Kind == "revert", RevertedBy: reverted[uint64(r.Tx)]})
	}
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
