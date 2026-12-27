package vrevision

import (
	"jighub/internal/autoria"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/prevision"
	"jighub/internal/vistazo"
	"jighub/internal/web/vistas/vbase"
	"slices"
	"time"
)

// Los mismos plazos de parada que el vistazo (internal/vistazo), que usan la API y /mcp.
const (
	stalledAfter      = vistazo.StalledAfter
	childStalledAfter = vistazo.ChildStalledAfter
)

// SwarmCard es una carpeta ocupada: quién, en qué, desde cuándo y qué lleva.
type SwarmCard struct {
	Folder    string
	Agent     string
	Model     string
	Task      string
	BaseTx    uint64
	Behind    int
	Draft     int // archivos del borrador (última foto)
	Paths     []string
	PathsMore int
	Since     time.Time
	LastPhoto time.Time
	Photos    int
	Stalled   bool
	// P16: con presencia el estado no sale de las fotos. Sin señal no es parado ni terminado.
	Presence bool
	NoSignal bool
	NoFolder bool      // la fila ya no tiene carpeta: `Folder` es su id
	Active   time.Time // última actividad
	Running  time.Time // comando en marcha desde
	Seen     time.Time // último latido
	Recent   []LandRef
	// P14: la carpeta de un subagente (su `Agent` es el agent_path) cuelga de la del agente que lo lanzó.
	Subtask     string
	Parent      string      // carpeta del padre; vacía en una sesión raíz
	ParentAgent string      // agente que lo lanzó
	ParentGone  bool        // el padre ya no está ocupado: el hijo se muestra suelto
	Children    []SwarmCard // subagentes directos, con los suyos dentro
	Subs        int         // subagentes en todo el árbol de esta carpeta
	SubsStalled int         // de ellos, los que llevan mucho parados
	// Said es lo que su agente dice de sí (docs/diseno/AVANCE-DE-AGENTES.md). Su palabra: no cambia si está parado.
	Said *issues.AgentLine
}

// saysStuck dice si ella o un subagente suyo dice estar atascado.
func (c SwarmCard) SaysStuck() bool {
	return c.Said != nil && c.Said.Stuck || slices.ContainsFunc(c.Children, SwarmCard.SaysStuck)
}

// LandRef es un land reciente de un agente, con su estado respecto al verde.
type LandRef struct {
	Tx     uint64
	Motive string
	At     time.Time
	State  vbase.TxState
}

// AgentRecent es la actividad reciente de un agente (esté o no trabajando ahora).
type AgentRecent struct {
	Agent string
	Busy  bool
	Lands int
	Last  []LandRef
}

// SwarmVM es el dato de la pantalla Enjambre.
type SwarmVM struct {
	vbase.Page
	Outsider  bool
	Halt      vbase.SwarmHaltVM // parada del enjambre (parada.go); la ve también quien no es miembro, sin el motivo
	CanHalt   bool
	Busy      int
	Free      int
	Cards     []SwarmCard // sesiones raíz; los subagentes van anidados en `Children`
	Subagents int         // carpetas ocupadas que son subagentes (en cualquier nivel)
	Hot       []jigd.HotZone
	Concerns  []jigd.Concern
	Queue     jigd.Queue
	HasQueue  bool
	Recent    []AgentRecent
	Facts     []vbase.FactVM // lo hecho fuera del código (hechos.go); solo en la página entera
	Done      []SubDone      // subagentes que ya terminaron
	Approvals jigd.ApprovalCounts
	Vista     vistazo.View // lo atascado y lo que espera a una persona (vistazo.go); va arriba
	// Forecast es a qué hora se acabaría el trabajo o el presupuesto (prevision.go); solo para miembros.
	Forecast *prevision.Forecast
	// SaidElsewhere es lo que dicen de sí los agentes sin carpeta ocupada.
	SaidElsewhere []issues.AgentLine
	// Intents son los avisos vivos de «voy a tocar» de todo el proyecto. Texto ajeno: la nota llega sin claves.
	Intents       []autoria.Intent
	IntentsUnread bool
	Window        int // cuántos @N recientes cubre el historial por agente
	Fragment      string
	// Suits es «qué agente conviene»: solo para miembros y solo en la página entera.
	Suits *SuitsVM
}

// presence pone el estado según la presencia de P16; `nowMs` es la hora del servidor, para no depender del reloj local.
func (c *SwarmCard) PresenceV(p jigd.Presence, nowMs int64) {
	if nowMs == 0 {
		nowMs = time.Now().UnixMilli()
	}
	c.Presence, c.NoSignal, c.NoFolder = true, p.Expired, c.Folder == p.ID
	c.Active = time.UnixMilli(p.ActiveMs)
	if p.RunningSinceMs != nil {
		c.Running = time.UnixMilli(*p.RunningSinceMs)
	}
	if p.SeenMs > 0 {
		c.Seen = time.UnixMilli(p.SeenMs)
	}
	c.Stalled = p.Idle(nowMs) > c.StalledAfter()
	if c.Draft == 0 {
		c.Draft = len(c.Paths) + p.OmittedPaths
	}
}

// lastSign es la última señal de vida que se conoce de la fila.
func (c SwarmCard) LastSign() time.Time {
	if c.Presence {
		return c.Active
	}
	return c.LastPhoto
}

func (c SwarmCard) StalledAfter() time.Duration {
	if c.Parent != "" {
		return childStalledAfter
	}
	return stalledAfter
}
