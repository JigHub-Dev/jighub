package web

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"time"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/claves"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/prevision"
	"jighub/internal/store"
	"jighub/internal/vistazo"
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
func (c SwarmCard) saysStuck() bool {
	return c.Said != nil && c.Said.Stuck || slices.ContainsFunc(c.Children, SwarmCard.saysStuck)
}

// stuckFirst compara poniendo delante a quien dice estar atascado.
func stuckFirst(a, b SwarmCard) int {
	switch x, y := a.saysStuck(), b.saysStuck(); {
	case x == y:
		return 0
	case x:
		return -1
	}
	return 1
}

// LandRef es un land reciente de un agente, con su estado respecto al verde.
type LandRef struct {
	Tx     uint64
	Motive string
	At     time.Time
	State  TxState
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
	Page
	Outsider  bool
	Halt      swarmHaltVM // parada del enjambre (parada.go); la ve también quien no es miembro, sin el motivo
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
	Facts     []FactVM  // lo hecho fuera del código (hechos.go); solo en la página entera
	Done      []SubDone // subagentes que ya terminaron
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
}

const swarmWindow = 80

type swarmRaw struct {
	Board    jigd.Board
	HasBoard bool
}

// loadSwarmRaw lee `board`; es pequeño y se guarda unos segundos, porque la pantalla se sondea. La cola de land (`queue`, P4.3) tiene
// su propia copia (`loadQueue`): la pantalla Cola y el resumen de aquí leen la misma.
func (s *Server) loadSwarmRaw(ctx context.Context, p store.Project) swarmRaw {
	r, _ := memo(s.cache, "swarm:"+jigKey(p), 3*time.Second, func() (swarmRaw, error) {
		var out swarmRaw
		if b, err := s.jd.Board(ctx, p.JigdProject); err == nil {
			out.Board, out.HasBoard = b, true
		}
		return out, nil
	})
	return r
}

func (s *Server) swarm(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	vm, ok := s.swarmVM(w, r, ref, u)
	if !ok {
		return
	}
	if !vm.Outsider {
		vm.Facts = s.projectFacts(r.Context(), ref.Project)
	}
	s.render(w, r, http.StatusOK, swarmPage(vm))
}

// swarmFragment es lo que sondea la pantalla: solo la zona viva.
func (s *Server) swarmFragment(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	vm, ok := s.swarmVM(w, r, ref, u)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, swarmLive(vm))
}

func (s *Server) swarmVM(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (SwarmVM, bool) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "enjambre", "Enjambre", Crumb{Label: "Enjambre"})
	if err != nil {
		s.jigdFail(w, r, err)
		return SwarmVM{}, false
	}
	s.touch(ref)
	st := *pg.Status
	vm := SwarmVM{Page: pg, Busy: st.Busy, Outsider: !s.isMember(ctx, ref.Project, u), Window: swarmWindow}
	for _, f := range st.Folders {
		if f.State != "busy" {
			vm.Free++
		}
	}
	vm.Halt, vm.CanHalt = s.swarmHaltState(ctx, ref.Project), u != nil && s.can(ctx, u, authz.ProjectSettings, ref)
	if vm.Outsider {
		// Un anónimo solo ve cuántos agentes trabajan y el verde (COMUNIDAD §3 y decisión 7): las carpetas enseñan tareas y
		// rutas sin terminar.
		return vm, true
	}
	vm.Vista = s.swarmVista(ctx, ref, u, st.Folders)
	vm.Intents, vm.IntentsUnread = s.swarmIntents(ctx, ref.Project)
	vm.Forecast = s.swarmForecast(ctx, ref)
	raw := s.loadSwarmRaw(ctx, ref.Project)
	vm.Hot, vm.Concerns, vm.Approvals = raw.Board.HotZones, raw.Board.Concerns, raw.Board.Approvals
	vm.Queue, vm.HasQueue = s.loadQueue(ctx, ref.Project)
	byFolder := map[string]jigd.BoardFolder{}
	for _, b := range raw.Board.Folders {
		byFolder[b.Folder] = b
	}
	s.refreshInline(ctx, ref.Project, st.Tip)
	rows, _ := s.q.ListRecentTrunk(ctx, store.ListRecentTrunkParams{ProjectID: ref.Project.ID, Limit: swarmWindow})
	byAgent := map[string][]LandRef{}
	counts := map[string]int{}
	var order []string
	for _, row := range rows {
		counts[row.Agent]++
		if _, ok := byAgent[row.Agent]; !ok {
			order = append(order, row.Agent)
		}
		if len(byAgent[row.Agent]) < 3 {
			rec := jigd.Record{Tx: uint64(row.Tx), Kind: jigd.Kind{Type: row.Kind}}
			if row.OfTx != nil {
				of := uint64(*row.OfTx)
				rec.Kind.Of = &of
			}
			byAgent[row.Agent] = append(byAgent[row.Agent], LandRef{Tx: rec.Tx, Motive: row.Motive, At: row.LandedAt.Time, State: st.stateOf(rec)})
		}
	}
	var motives []*string
	for _, lands := range byAgent {
		motives = append(motives, motiveFields(lands, func(l *LandRef) *string { return &l.Motive })...)
	}
	s.titleMotives(ctx, ref.Project.ID, motives...)
	busy := map[string]bool{}
	said, loose := vistazo.ByFolder(st.Folders, vm.Vista.Said)
	vm.SaidElsewhere = loose
	var cards []SwarmCard
	for _, f := range st.Folders {
		if f.State != "busy" || f.Agent == nil {
			continue
		}
		c := SwarmCard{Folder: f.Folder, Agent: *f.Agent, BaseTx: f.BaseTx, Draft: f.DraftTotal, Paths: f.Paths, Photos: f.Photos}
		if f.ParentFolder != nil {
			c.Parent = *f.ParentFolder
		}
		if f.AgentParent != nil {
			c.ParentAgent = *f.AgentParent
		}
		if f.Subtask != nil {
			c.Subtask = *f.Subtask
		}
		if f.Model != nil {
			c.Model = *f.Model
		}
		if f.Task != nil {
			c.Task = *f.Task
		}
		if f.BusySinceMs > 0 {
			c.Since = time.UnixMilli(f.BusySinceMs)
		}
		if f.LastPhotoMs > 0 {
			c.LastPhoto = time.UnixMilli(f.LastPhotoMs)
		}
		if b, ok := byFolder[f.Folder]; ok {
			c.Behind, c.PathsMore = b.Behind, b.PathsMore
			if c.Draft == 0 {
				c.Draft = b.Files
			}
			if len(c.Paths) == 0 {
				c.Paths = b.Paths
			}
			c.Stalled = b.IdleS > int64(c.stalledAfter()/time.Second)
		} else if !c.LastPhoto.IsZero() {
			c.Stalled = time.Since(c.LastPhoto) > c.stalledAfter()
		}
		if f.Reported() {
			c.presence(f.Presence, raw.Board.NowMs)
		}
		if x, has := said[f.Folder]; has {
			c.Said = &x
		}
		c.Recent = byAgent[c.Agent]
		busy[c.Agent] = true
		cards = append(cards, c)
	}
	vm.Cards, vm.Subagents = swarmTree(cards)
	vm.Done = s.subagentsDone(ctx, ref.Project)
	for _, a := range order {
		vm.Recent = append(vm.Recent, AgentRecent{Agent: a, Busy: busy[a], Lands: counts[a], Last: byAgent[a]})
	}
	return vm, true
}

// swarmIntents son los avisos de «voy a tocar» que aún no vencieron; unread dice que no se pudieron leer. Solo para miembros.
func (s *Server) swarmIntents(ctx context.Context, p store.Project) (live []autoria.Intent, unread bool) {
	live, err := autoria.LiveIntents(ctx, s.pool, p.ID, time.Now())
	if err != nil {
		slog.WarnContext(ctx, "web: avisos de intención del enjambre", "proyecto", p.Slug, "error", err)
		return nil, true
	}
	for i := range live {
		live[i].Note = claves.Redact(live[i].Note)
	}
	return live, false
}

// presence pone el estado según la presencia de P16; `nowMs` es la hora del servidor, para no depender del reloj local.
func (c *SwarmCard) presence(p jigd.Presence, nowMs int64) {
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
	c.Stalled = p.Idle(nowMs) > c.stalledAfter()
	if c.Draft == 0 {
		c.Draft = len(c.Paths) + p.OmittedPaths
	}
}

// lastSign es la última señal de vida que se conoce de la fila.
func (c SwarmCard) lastSign() time.Time {
	if c.Presence {
		return c.Active
	}
	return c.LastPhoto
}

func (c SwarmCard) stalledAfter() time.Duration {
	if c.Parent != "" {
		return childStalledAfter
	}
	return stalledAfter
}

// swarmTree arma el árbol de P14 con las carpetas ocupadas. `folders` da `parent_folder` en cada carpeta de subagente:
// las raíces son las que no tienen padre o cuyo padre ya no está ocupado (se marcan `ParentGone`). Devuelve las raíces,
// la más activa primero, y cuántas carpetas son subagentes.
//
// Un padre que espera a subagentes activos no cuenta como parado: lleva rato sin foto porque delegó, no porque se haya
// colgado. Si todos sus hijos están parados, el aviso va en él y en cada hijo.
func swarmTree(cards []SwarmCard) ([]SwarmCard, int) {
	byFolder := map[string]int{}
	for i, c := range cards {
		byFolder[c.Folder] = i
	}
	kids := map[string][]int{}
	var roots []int
	subagents := 0
	for i, c := range cards {
		if c.Parent == "" {
			roots = append(roots, i)
			continue
		}
		subagents++
		if _, ok := byFolder[c.Parent]; ok && c.Parent != c.Folder {
			kids[c.Parent] = append(kids[c.Parent], i)
		} else {
			cards[i].ParentGone = true
			roots = append(roots, i)
		}
	}
	seen := map[string]bool{}
	var build func(i int) SwarmCard
	build = func(i int) SwarmCard {
		c := cards[i]
		seen[c.Folder] = true
		idx := kids[c.Folder]
		sort.SliceStable(idx, func(a, b int) bool { return cards[idx[a]].Since.Before(cards[idx[b]].Since) })
		active := 0
		for _, k := range idx {
			if seen[cards[k].Folder] {
				continue // un ciclo en parent_folder: no se repite
			}
			child := build(k)
			c.Children = append(c.Children, child)
			c.Subs += 1 + child.Subs
			c.SubsStalled += child.SubsStalled
			if child.Stalled {
				c.SubsStalled++
			} else if !child.NoSignal {
				active++
			}
		}
		if len(c.Children) > 0 && active > 0 {
			c.Stalled = false
		}
		slices.SortStableFunc(c.Children, stuckFirst)
		return c
	}
	var out []SwarmCard
	for _, i := range roots {
		if !seen[cards[i].Folder] {
			out = append(out, build(i))
		}
	}
	// Carpetas en un ciclo no cuelgan de ninguna raíz: salen sueltas para que no se pierdan.
	for i := range cards {
		if !seen[cards[i].Folder] {
			cards[i].ParentGone = true
			out = append(out, build(i))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].lastSign().After(out[j].lastSign()) })
	slices.SortStableFunc(out, stuckFirst) // quien dice estar atascado, arriba
	return out, subagents
}

// touch avisa al Watcher de que alguien mira el proyecto: sondea rápido unos segundos.
func (s *Server) touch(ref ProjectRef) {
	if s.vivo.watch != nil {
		s.vivo.watch.Touch(ref.Project.JigdProject)
	}
}
