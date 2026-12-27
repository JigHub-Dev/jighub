// Package community es la capa de comunidad de jighub (docs/diseno/COMUNIDAD.md): estrellas, observar, seguir, perfiles
// con cifras honestas, explorar con «verde como filtro anti-slop», reputación interna, moderación, derivados y discusiones.
//
// No decide permisos de lectura (eso es de authz.Can en la capa web): cada operación recibe quién actúa y comprueba solo lo
// propio de la comunidad: bloqueos, cupos por reputación y que lo pedido tenga sentido. Todo lo que muestra son hechos de
// jig (lands que siguen en el tronco, revertidos con la persona como culpable) leídos del índice reconstruible del tronco.
package community

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Errores que la capa web traduce en avisos para la persona.
var (
	ErrBlocked     = userError{textos.ComunidadDominioBloqueo}
	ErrSelf        = userError{textos.ComunidadDominioContigoMismo}
	ErrQuota       = userError{textos.ComunidadDominioCupoHoy}
	ErrNotFound    = userError{textos.ComunidadDominioNoExiste}
	ErrBadInput    = userError{textos.ComunidadDominioDatoNoValido}
	ErrNeedAccount = userError{textos.ComunidadDominioHaceFaltaCuenta}
	ErrDuplicate   = userError{textos.ComunidadDominioYaReportado}
)

// userError es un error que se le puede mostrar tal cual a la persona (la capa web lo distingue de un fallo nuestro). Lleva su
// mensaje en los dos idiomas; Error() sigue dando el español.
type userError struct{ t idioma.Texto }

func (e userError) Error() string       { return e.t.En(idioma.ES) }
func (e userError) Texto() idioma.Texto { return e.t }

// dataError es un userError cuyo mensaje lleva datos: lo compone al enseñarlo, en el idioma de quien mira. errors.As(err,
// &userError) también lo encuentra.
type dataError struct {
	say func(context.Context) string
}

func userData(say func(context.Context) string) error { return &dataError{say} }

func (e *dataError) Error() string                      { return e.say(enEspanol) }
func (e *dataError) Mensaje(ctx context.Context) string { return e.say(ctx) }

// As hace que un mensaje con datos cuente como userError (IsUser).
func (e *dataError) As(target any) bool {
	_, ok := target.(*userError)
	return ok
}

// enEspanol es el contexto con el que se escribe en español lo que no depende de quien mira.
var enEspanol = idioma.Con(context.Background(), string(idioma.ES))

// IsUser dice si el error es un mensaje para la persona y no un fallo del servidor.
func IsUser(err error) bool {
	var u userError
	return errors.As(err, &u)
}

// Service reúne la base de datos. Es seguro usarlo desde varias rutas a la vez.
type Service struct {
	pool    *pgxpool.Pool
	q       store.Querier
	copying sync.Map // quién está copiando un proyecto ahora (CopySlot)
	access  Access   // roles en un proyecto; lo conecta la capa web (limits.go)
	events  Events   // avisos de moderación; los conecta la capa web (sanctions.go)
	// Quota aplica el límite de proyectos del plan al derivar (modo cloud). nil: nada se limita.
	Quota *quota.Service
	// Space aplica el tope de espacio del dueño destino a la copia. nil: nada se limita.
	Space interface {
		HoldCopy(ctx context.Context, org, id uuid.UUID, from string) error
		Unhold(ctx context.Context, id uuid.UUID) error
	}
	// Daily es el cupo diario de proyectos por persona (nil: sin cupo).
	Daily *accounts.DailyLimit
	// Meter son los topes de lo que se escribe (nil: sin topes).
	Meter conv.Meter
	// First retiene la discusión de quien nunca ha participado (primeras.go); lo conecta la capa web. nil: nada espera.
	First FirstPosts
	// Revoked avisa a jigd de los runners que un veto revocó (accounts.Service); lo conecta la capa web. nil: nadie avisa.
	Revoked func(ctx context.Context, runners []uuid.UUID, reason string)
	// OnLimit cuenta fuera que se puso (who no vacío) o se quitó el límite de quién puede participar en un proyecto; lo conecta
	// la capa web. nil: nadie avisa.
	OnLimit func(ctx context.Context, p store.Project, who string, until time.Time)
	// OnOrgLimit es lo mismo para el límite de toda la organización: se llama una vez por cada proyecto al que alcanza
	// (org_limits.go). nil: nadie avisa.
	OnOrgLimit func(ctx context.Context, p store.Project, who string, until time.Time)
}

// New crea el servicio.
func New(pool *pgxpool.Pool, q store.Querier) *Service { return &Service{pool: pool, q: q} }

// Root es la cuenta que responde por otra: el responsable de un agente, o la propia cuenta. Cupos, bloqueos y reputación
// se aplican a la raíz, así que crear cien agentes no da cien cupos.
func Root(u store.User) uuid.UUID {
	if u.Kind == "agent" && u.ResponsibleUserID != nil {
		return *u.ResponsibleUserID
	}
	return u.ID
}

// Family son las cuentas de una raíz: ella misma y los agentes que cuelgan de ella.
func (s *Service) Family(ctx context.Context, root uuid.UUID) ([]store.User, error) {
	var self store.User
	var agents []store.User
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { self, err = s.q.GetUser(ctx, root); return },
		func(ctx context.Context) (err error) { agents, err = s.q.ListAgentsOfUser(ctx, &root); return },
	); err != nil {
		return nil, err
	}
	return append([]store.User{self}, agents...), nil
}

// FamilyIDs son los ids de Family.
func (s *Service) FamilyIDs(ctx context.Context, root uuid.UUID) ([]uuid.UUID, error) {
	fam, err := s.Family(ctx, root)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(fam))
	for i, u := range fam {
		ids[i] = u.ID
	}
	return ids, nil
}

// Handles son los nombres de las cuentas de una familia (en minúsculas): lo que jig anota como `agent` y `human`.
func Handles(fam []store.User) []string {
	out := make([]string, len(fam))
	for i, u := range fam {
		out[i] = strings.ToLower(u.Handle)
	}
	return out
}

// JigNames son los nombres con los que jig anotó lo de estas cuentas: los de ahora (Handles) y los de antes de cambiarlos.
// Si los de antes no se pueden leer, quedan los de ahora: cuenta menos, nunca de más.
func (s *Service) JigNames(ctx context.Context, fam []store.User) []string {
	ids := make([]uuid.UUID, len(fam))
	for i, u := range fam {
		ids[i] = u.ID
	}
	former, err := s.q.ListFormerHandles(ctx, ids)
	if err != nil {
		slog.ErrorContext(ctx, "comunidad: no se pudieron leer los nombres de antes", "error", err)
	}
	return append(Handles(fam), former...)
}

// ---------- estrellas ----------

// Star destaca un proyecto. Quien está bloqueado en el proyecto no puede.
func (s *Service) Star(ctx context.Context, u store.User, p store.Project) error {
	if blocked, err := s.BlockedInProject(ctx, p.ID, u); err != nil {
		return err
	} else if blocked {
		return ErrBlocked
	}
	if err := s.Gate(ctx, p, u, ActStar); err != nil {
		return err
	}
	return s.q.StarProject(ctx, store.StarProjectParams{UserID: u.ID, ProjectID: p.ID})
}

// StarredLists son los nombres de las listas de la cuenta donde está el proyecto: de ahí sale al quitar la estrella.
func (s *Service) StarredLists(ctx context.Context, userID, projectID uuid.UUID) ([]string, error) {
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `SELECT l.name FROM project_lists l JOIN project_list_items i ON i.list_id = l.id
		WHERE l.user_id = $1 AND i.project_id = $2 ORDER BY l.created_at, l.name`, userID, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Unstar quita la estrella y saca el proyecto de las listas de la cuenta, todo o nada: las listas son de lo que destacó. Devuelve
// los nombres de las listas de donde salió; las listas se quedan, aunque vacías.
func (s *Service) Unstar(ctx context.Context, u store.User, p store.Project) ([]string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `WITH fuera AS (DELETE FROM project_list_items i USING project_lists l
			WHERE i.list_id = l.id AND l.user_id = $1 AND i.project_id = $2 RETURNING l.name, l.created_at)
		SELECT name FROM fuera ORDER BY created_at, name`, u.ID, p.ID)
	if err != nil {
		return nil, err
	}
	lists, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	if err := store.New(tx).UnstarProject(ctx, store.UnstarProjectParams{UserID: u.ID, ProjectID: p.ID}); err != nil {
		return nil, err
	}
	return lists, tx.Commit(ctx)
}

// ---------- observar ----------

// Niveles de observación que ve la persona. Se guardan como niveles de suscripción (internal/notify):
// todo = resumen por tarea de lo que hacen los agentes; excepciones = lo normal; nada = solo menciones.
const (
	WatchAll        = "todo"
	WatchExceptions = "excepciones"
	WatchNone       = "silencio"
	WatchOff        = "" // no observa
)

// Watch fija cómo observa una persona un proyecto. WatchOff deja de observar (conserva sus ajustes de avisos).
func (s *Service) Watch(ctx context.Context, u store.User, p store.Project, level string) error {
	switch level {
	case WatchOff:
		return s.q.ClearWatch(ctx, store.ClearWatchParams{UserID: u.ID, ProjectID: p.ID})
	case WatchAll, WatchExceptions, WatchNone:
		if u.Kind == "agent" {
			return ErrBadInput // los agentes consumen eventos por API, no avisos
		}
		return s.q.SetWatch(ctx, store.SetWatchParams{UserID: u.ID, ProjectID: p.ID, Level: level})
	}
	return ErrBadInput
}

// WatchLevel dice cómo observa la persona el proyecto: uno de los niveles o WatchOff.
func (s *Service) WatchLevel(ctx context.Context, userID, projectID uuid.UUID) (string, error) {
	w, err := s.q.GetWatch(ctx, store.GetWatchParams{UserID: userID, ProjectID: projectID})
	if errors.Is(err, pgx.ErrNoRows) {
		return WatchOff, nil
	}
	if err != nil {
		return "", err
	}
	if !w.Explicit {
		return WatchOff, nil
	}
	return w.Level, nil
}

// ---------- seguir ----------

// FollowUser sigue a una persona o a un agente. Seguir a un agente da un resumen semanal, no un aviso por land.
func (s *Service) FollowUser(ctx context.Context, follower store.User, target store.User) error {
	if follower.ID == target.ID {
		return ErrSelf
	}
	if err := s.AgentReach(ctx, follower, s.followScope(ctx, follower, target)); err != nil {
		return err
	}
	if blocked, err := s.Blocked(ctx, follower, target); err != nil {
		return err
	} else if blocked {
		return ErrBlocked
	}
	return s.q.FollowUser(ctx, store.FollowUserParams{FollowerID: follower.ID, FolloweeUserID: &target.ID})
}

// UnfollowUser deja de seguir.
func (s *Service) UnfollowUser(ctx context.Context, follower, target uuid.UUID) error {
	return s.q.UnfollowUser(ctx, store.UnfollowUserParams{FollowerID: follower, FolloweeUserID: &target})
}

// followScope es la organización de target a efectos de AgentReach: la de follower si target es de ella; si no, ninguna.
func (s *Service) followScope(ctx context.Context, follower, target store.User) uuid.UUID {
	if follower.ResponsibleOrgID == nil {
		return uuid.Nil
	}
	org := *follower.ResponsibleOrgID
	if target.ResponsibleOrgID != nil && *target.ResponsibleOrgID == org {
		return org
	}
	if _, err := s.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org, UserID: target.ID}); err == nil {
		return org
	}
	return uuid.Nil
}

// FollowOrg sigue a una organización.
func (s *Service) FollowOrg(ctx context.Context, follower store.User, orgID uuid.UUID) error {
	return s.FollowOrgAnnouncing(ctx, follower, orgID, nil)
}

// FollowOrgAnnouncing es FollowOrg y, con announcements, además elige el aviso de anuncios: las dos cosas o ninguna.
func (s *Service) FollowOrgAnnouncing(ctx context.Context, follower store.User, orgID uuid.UUID, announcements *bool) error {
	if err := s.AgentReach(ctx, follower, orgID); err != nil {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.FollowOrg(ctx, store.FollowOrgParams{FollowerID: follower.ID, FolloweeOrgID: &orgID}); err != nil || announcements == nil {
			return err
		}
		return s.SetOrgAnnouncements(ctx, follower.ID, orgID, *announcements)
	})
}

// UnfollowOrg deja de seguir.
func (s *Service) UnfollowOrg(ctx context.Context, follower, orgID uuid.UUID) error {
	return s.q.UnfollowOrg(ctx, store.UnfollowOrgParams{FollowerID: follower, FolloweeOrgID: &orgID})
}

// day es el inicio de la ventana de «hoy» para los cupos: las últimas 24 horas.
func since24h() time.Time { return time.Now().Add(-24 * time.Hour) }

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
