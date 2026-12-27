// Package topesagente son los topes que quien responde por un agente le pone: cambios por hora y archivos por cambio
// (docs/diseno/TOPES-DE-AGENTES.md). Al pasarse, el agente queda parado: es un tokens.Freno (sus tokens hacia jigd salen sin
// `land`) y se avisa a quien responde por él. Cuenta lo indexado del tronco y, además, lo que el índice aún no tiene
// (pendientes.go). Con `jig` directo jighub no decide cada cambio: los topes van en el token (TokenCaps) y jig los hace cumplir,
// y además el siguiente token de un agente parado sale sin `land`.
//
// Quién puede poner, quitar o reanudar (authz.AgentManage, una persona) lo comprueba quien llama.
package topesagente

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tokens"
)

// Lo más que admite cada tope, y lo que se guarda en memoria el estado: un token mira todos los proyectos seguidos.
const (
	MaxPerHour = 1000
	MaxFiles   = 20000

	cacheFor = 2 * time.Second
	cacheMax = 1000
)

// ErrRange: un número fuera de lo admitido.
var ErrRange = errors.New(RangeText(idioma.Con(context.Background(), "es")))

// RangeText es ErrRange en el idioma de ctx.
func RangeText(ctx context.Context) string {
	return textos.EnjambreAccesoTopeRango.T(ctx, MaxPerHour, MaxFiles)
}

// Limits son los topes; 0 es «sin tope».
type Limits struct{ PerHour, MaxFiles int }

// Big es el cambio que pasó el tope de archivos.
type Big struct {
	Project uuid.UUID
	Tx      uint64
	Files   int
}

// State es cómo está un agente frente a sus topes.
type State struct {
	Limits
	LastHour int       // cambios entrados en la última hora, desde la última reanudación
	HourFull bool      // ya no cabe otro en esta hora
	Until    time.Time // cuándo vuelve a caber; cero si no está parado por la hora
	Big      *Big      // el cambio grande que lo dejó parado hasta que lo reanuden
}

// Set dice si tiene algún tope.
func (s State) Set() bool { return s.PerHour > 0 || s.MaxFiles > 0 }

// Stopped dice si está parado.
func (s State) Stopped() bool { return s.HourFull || s.Big != nil }

// Motivo es la frase que leen la persona y el agente; vacía si no está parado. Es la de la API y los avisos, en español.
func (s State) Motivo() string { return s.MotivoPara(idioma.Con(context.Background(), "es")) }

// MotivoPara es Motivo en el idioma de ctx, para la web.
func (s State) MotivoPara(ctx context.Context) string {
	switch {
	case s.Big != nil:
		return textos.EnjambreAccesoTopeArchivos.T(ctx, s.Big.Tx, s.Big.Files, s.MaxFiles)
	case s.HourFull:
		return textos.EnjambreAccesoTopeHora.T(ctx, s.PerHour, idioma.DiaHora(ctx, s.Until.Local()))
	}
	return ""
}

// Publisher avisa; lo cumple *notify.Hub.
type Publisher interface {
	Publish(ctx context.Context, ev notify.Event) (bool, error)
}

// Service lee y cambia los topes.
type Service struct {
	Q store.Querier
	// Jig lee lo que el índice aún no tiene; sin él solo se cuenta lo indexado.
	Jig Jig
	// IndexCurrent dice si el índice del tronco de un proyecto tiene ya todo lo que entró (live.Watcher). Con nil no se sabe, y la
	// punta se pide a jig.
	IndexCurrent func(project uuid.UUID) bool
	// Hub avisa a quien responde por el agente; sin él se para igual, sin avisar.
	Hub Publisher
	Now func() time.Time
	// OnStop se llama tras cada cambio visto de un agente que está parado, con el proyecto del cambio que lo paró; quien lo
	// reciba no repite la misma parada (webhooks).
	OnStop func(ctx context.Context, project uuid.UUID, agent store.User, st State, at time.Time)

	mu    sync.Mutex
	cache map[uuid.UUID]cached
	heads map[string]head // la punta en jig de cada proyecto, para no pedirla por cada agente
	// turns y flying: los cambios que están entrando ahora, por agente (Hold).
	turns  map[uuid.UUID]*sync.Mutex
	flying map[uuid.UUID]int
}

func (s *Service) turn(agent uuid.UUID) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.turns == nil {
		s.turns = map[uuid.UUID]*sync.Mutex{}
	}
	if s.turns[agent] == nil {
		s.turns[agent] = &sync.Mutex{}
	}
	return s.turns[agent]
}

// flyingAdd suma n a los cambios de agent que están entrando y devuelve cuántos quedan.
func (s *Service) flyingAdd(agent uuid.UUID, n int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flying == nil {
		s.flying = map[uuid.UUID]int{}
	}
	s.flying[agent] += n
	return s.flying[agent]
}

type head struct {
	at  time.Time
	tip uint64
}

type cached struct {
	at time.Time
	st State
}

// Clock es la hora del servicio (Now en las pruebas).
func (s *Service) Clock() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func stamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func (s *Service) maintenance(ctx context.Context) context.Context {
	return rls.Maintenance(ctx, "topes de un agente: sus cambios en todos los proyectos") // idioma: no
}

// State es el estado del agente en `ahora`. handle es el nombre con que jig anota sus cambios.
func (s *Service) State(ctx context.Context, agent uuid.UUID, handle string, ahora time.Time) (State, error) {
	s.mu.Lock()
	c, ok := s.cache[agent]
	s.mu.Unlock()
	if age := ahora.Sub(c.at); ok && age >= 0 && age < cacheFor {
		return c.st, nil
	}
	st, err := s.read(s.maintenance(ctx), agent, handle, ahora, false)
	if err != nil {
		return State{}, err
	}
	s.mu.Lock()
	if s.cache == nil || len(s.cache) >= cacheMax {
		s.cache = map[uuid.UUID]cached{}
	}
	s.cache[agent] = cached{ahora, st}
	s.mu.Unlock()
	return st, nil
}

// Forget olvida lo guardado de un agente y las puntas: la siguiente lectura va a la base y a jig.
func (s *Service) Forget(agent uuid.UUID) {
	s.mu.Lock()
	delete(s.cache, agent)
	clear(s.heads)
	s.mu.Unlock()
}

// read lee el estado. fresh: con la punta de jig de ahora mismo, sin la guardada.
func (s *Service) read(ctx context.Context, agent uuid.UUID, handle string, ahora time.Time, fresh bool) (State, error) {
	var st State
	row, err := s.Q.AgentLimitsGet(ctx, agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	var resumed time.Time
	if row.ResumedAt.Valid {
		resumed = row.ResumedAt.Time
	}
	if row.PerHour == nil && row.MaxFiles == nil {
		return st, nil
	}
	sinceHour := later(ahora.Add(-time.Hour), resumed)
	sinceBig := later(row.FilesFrom.Time, resumed)
	from := sinceHour
	if row.MaxFiles != nil && (row.PerHour == nil || sinceBig.Before(from)) {
		from = sinceBig
	}
	// Antes que el índice: lo que se indexe entre las dos lecturas sale en las dos, no en ninguna.
	pending, err := s.unindexed(ctx, handle, from, ahora, fresh)
	if err != nil {
		return State{}, fmt.Errorf("%w: %w", ErrCount, err)
	}
	if row.PerHour != nil {
		st.PerHour = int(*row.PerHour)
		lands, err := s.Q.AgentLandsSince(ctx, store.AgentLandsSinceParams{Agent: handle, Since: stamp(sinceHour), MaxRows: MaxPerHour + 1})
		if err != nil {
			return State{}, fmt.Errorf("%w: %w", ErrCount, err)
		}
		seen := map[landKey]bool{}
		var times []time.Time
		for _, l := range lands {
			seen[landKey{l.ProjectID, l.Tx}] = true
			times = append(times, l.LandedAt.Time)
		}
		for _, l := range pending {
			if !seen[l.landKey] && l.at.After(sinceHour) {
				seen[l.landKey] = true
				times = append(times, l.at)
			}
		}
		slices.SortFunc(times, func(a, b time.Time) int { return b.Compare(a) })
		st.LastHour = len(times)
		if len(times) >= st.PerHour { // del más nuevo al más viejo: al salir este de la hora, cabe otro
			st.HourFull, st.Until = true, times[st.PerHour-1].Add(time.Hour)
		}
	}
	if row.MaxFiles != nil {
		st.MaxFiles = int(*row.MaxFiles)
		big, err := s.Q.AgentBigLand(ctx, store.AgentBigLandParams{Agent: handle, Since: stamp(sinceBig), MaxFiles: *row.MaxFiles})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			for _, l := range pending {
				if l.files > st.MaxFiles && l.at.After(sinceBig) {
					st.Big = &Big{Project: l.project, Tx: uint64(l.tx), Files: l.files}
					break
				}
			}
		case err != nil:
			return State{}, fmt.Errorf("%w: %w", ErrCount, err)
		default:
			st.Big = &Big{Project: big.ProjectID, Tx: uint64(big.Tx), Files: int(big.Files)}
		}
	}
	return st, nil
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// Save pone o cambia los topes; los dos a cero los quita.
func (s *Service) Save(ctx context.Context, agent, by uuid.UUID, l Limits) error {
	if l.PerHour < 0 || l.PerHour > MaxPerHour || l.MaxFiles < 0 || l.MaxFiles > MaxFiles {
		return ErrRange
	}
	defer s.Forget(agent)
	if l == (Limits{}) {
		return s.Q.AgentLimitsDelete(ctx, agent)
	}
	return s.Q.AgentLimitsPut(ctx, store.AgentLimitsPutParams{AgentID: agent, PerHour: opt(l.PerHour), MaxFiles: opt(l.MaxFiles), SetBy: by, Now: stamp(s.Clock())})
}

func opt(n int) *int32 {
	if n == 0 {
		return nil
	}
	v := int32(n)
	return &v
}

// Resume levanta la parada: lo de antes ya no cuenta. Los topes siguen.
func (s *Service) Resume(ctx context.Context, agent uuid.UUID) error {
	defer s.Forget(agent)
	if err := s.Q.AgentLimitsResume(ctx, store.AgentLimitsResumeParams{AgentID: agent, Now: stamp(s.Clock())}); err != nil {
		return err
	}
	// Sus avisos de «se paró» ya no esperan a nadie. Ya está reanudado: si no se pueden cerrar, solo quedan en «Avisos».
	all := s.maintenance(ctx)
	u, err := s.Q.GetUser(all, agent)
	if err == nil {
		err = s.Q.DoneAskNotices(all, store.DoneAskNoticesParams{Kind: string(notify.KindAgentLimit), Subject: u.Handle})
	}
	if err != nil {
		slog.WarnContext(ctx, "topes: no se cerraron los avisos de la parada", "agente", agent, "error", err)
	}
	return nil
}

// TokenCaps son los topes que lleva el token del agente para que jig los mire antes de que entre un cambio (tokens.Exchanger.Caps);
// 0 es «sin tope». jig cuenta la hora por proyecto y por su cuenta, sin saber de reanudaciones: durante la hora que sigue a una,
// el tope por hora no va en el token y lo mira solo jighub.
func (s *Service) TokenCaps(ctx context.Context, agent uuid.UUID) (perHour, maxFiles int, err error) {
	row, err := s.Q.AgentLimitsGet(s.maintenance(ctx), agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	if row.PerHour != nil && (!row.ResumedAt.Valid || s.Clock().Sub(row.ResumedAt.Time) >= time.Hour) {
		perHour = int(*row.PerHour)
	}
	if row.MaxFiles != nil {
		maxFiles = int(*row.MaxFiles)
	}
	return perHour, maxFiles, nil
}

// Freno es la regla de la puerta de entrada (tokens.Exchanger.Frenos). El tope es del agente, no del proyecto.
func (s *Service) Freno() tokens.Freno {
	return func(ctx context.Context, actor authz.Actor, _ store.Project, ahora time.Time) (*tokens.Veto, error) {
		if actor.Kind != "agent" {
			return nil, nil
		}
		st, err := s.State(ctx, actor.ID, actor.Handle, ahora)
		if errors.Is(err, ErrCount) {
			slog.WarnContext(ctx, "topes: no se pudo contar", "agente", actor.Handle, "error", err)
			return &tokens.Veto{Motivo: MsgNoCount}, nil
		}
		if err != nil || !st.Stopped() {
			return nil, err
		}
		return &tokens.Veto{Motivo: st.Motivo(), Hasta: st.Until}, nil
	}
}

// OnLand mira, tras un cambio que jighub vio entrar en p, si su agente quedó parado, y avisa. No devuelve error: quien observa el
// tronco no se detiene por un aviso.
func (s *Service) OnLand(ctx context.Context, p store.Project, handle string) {
	ctx = s.maintenance(ctx)
	agent, err := s.Q.GetUserByHandle(ctx, handle)
	if err != nil || agent.Kind != "agent" || agent.Handle != handle {
		return
	}
	s.Forget(agent.ID)
	ahora := s.Clock()
	st, err := s.State(ctx, agent.ID, agent.Handle, ahora)
	if err != nil {
		slog.WarnContext(ctx, "topes: no se pudo comprobar", "agente", handle, "error", err)
		return
	}
	if !st.Stopped() {
		return
	}
	// Un aviso por cambio grande y, por la hora, uno como mucho en cada hora de reloj.
	key := "hora:" + ahora.UTC().Format("2006010215")
	where := p.ID
	if st.Big != nil {
		key, where = fmt.Sprintf("archivos:%s:%d", st.Big.Project, st.Big.Tx), st.Big.Project
	}
	if s.OnStop != nil {
		s.OnStop(ctx, where, agent, st, ahora)
	}
	s.Tell(ctx, agent, agent.Handle+" está parado por un tope", st.Motivo(), key) // idioma: no
}

// Tell avisa a quien responde por el agente: su responsable, o las dueñas de la organización responsable. La misma key
// avisa una sola vez.
func (s *Service) Tell(ctx context.Context, agent store.User, title, body, key string) {
	if s.Hub == nil {
		return
	}
	ctx = s.maintenance(ctx)
	to, err := authz.Responsibles(ctx, s.Q, agent)
	if err != nil {
		slog.WarnContext(ctx, "topes: no se supo a quién avisar", "agente", agent.Handle, "error", err)
		return
	}
	if len(to) == 0 {
		return
	}
	if _, err := s.Hub.Publish(ctx, notify.Event{Kind: notify.KindAgentLimit, Targets: to, Actor: agent.Handle, Subject: agent.Handle,
		Title: title, Body: body, Href: "/ajustes/agentes/" + agent.Handle, Mail: notify.CatReply,
		Key: "tope-agente:" + agent.ID.String() + ":" + key}); err != nil {
		slog.WarnContext(ctx, "topes: aviso sin publicar", "agente", agent.Handle, "error", err)
	}
}
