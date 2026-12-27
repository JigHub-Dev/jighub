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
	"jighub/internal/db"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/vistazo"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// stuckFirst compara poniendo delante a quien dice estar atascado.
func stuckFirst(a, b vrevision.SwarmCard) int {
	switch x, y := a.SaysStuck(), b.SaysStuck(); {
	case x == y:
		return 0
	case x:
		return -1
	}
	return 1
}

const swarmWindow = 80

// loadSwarmRaw lee `board`; es pequeño y se guarda unos segundos, porque la pantalla se sondea. La cola de land (`queue`, P4.3) tiene
// su propia copia (`loadQueue`): la pantalla Cola y el resumen de aquí leen la misma.
// Si jig no contesta sale vacío y no se guarda: la siguiente visita lo vuelve a pedir.
func (s *Server) loadSwarmRaw(ctx context.Context, p store.Project) jigd.Board {
	b, err := memo(s.cache, "swarm:"+s.llave(ctx, p), 3*time.Second, func() (jigd.Board, error) {
		return s.jd.Board(ctx, p.JigdProject)
	})
	if err != nil {
		slog.DebugContext(ctx, "enjambre: tablero sin leer", "proyecto", p.Slug, "error", err)
		return jigd.Board{}
	}
	return b
}

func (s *Server) swarm(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	vm, ok := s.swarmVM(w, r, ref, u)
	if !ok {
		return
	}
	if !vm.Outsider {
		_ = db.Juntas(r.Context(),
			func(ctx context.Context) error { vm.Facts = s.projectFacts(ctx, ref.Project); return nil },
			func(ctx context.Context) error { vm.Suits = s.swarmSuits(ctx, ref); return nil })
	}
	s.render(w, r, http.StatusOK, vrevision.SwarmPage(vm))
}

// swarmFragment es lo que sondea la pantalla: solo la zona viva.
func (s *Server) swarmFragment(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	vm, ok := s.swarmVM(w, r, ref, u)
	if !ok {
		return
	}
	s.fragment(w, r, http.StatusOK, vrevision.SwarmLive(vm))
}

func (s *Server) swarmVM(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (vrevision.SwarmVM, bool) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "enjambre", textos.BarraEnjambre.T(ctx), vbase.Crumb{Label: textos.BarraEnjambre.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return vrevision.SwarmVM{}, false
	}
	s.touch(ref)
	st := *pg.Status
	vm := vrevision.SwarmVM{Page: pg, Busy: st.Busy, Outsider: !s.isMember(ctx, ref.Project, u), Window: swarmWindow}
	for _, f := range st.Folders {
		if f.State != "busy" {
			vm.Free++
		}
	}
	vm.CanHalt = u != nil && s.can(ctx, u, authz.ProjectSettings, ref)
	if vm.Outsider {
		vm.Halt = s.swarmHaltState(ctx, ref.Project)
		// Un anónimo solo ve cuántos agentes trabajan y el verde (COMUNIDAD §3 y decisión 7): las carpetas enseñan tareas y
		// rutas sin terminar.
		return vm, true
	}
	vm.Vista = s.swarmVista(ctx, ref, u, st.Folders)
	vm.Forecast = s.swarmForecast(ctx, ref)
	board := s.loadSwarmRaw(ctx, ref.Project)
	vm.Hot, vm.Concerns, vm.Approvals = board.HotZones, board.Concerns, board.Approvals
	vm.Queue, vm.HasQueue = s.loadQueue(ctx, ref.Project)
	byFolder := map[string]jigd.BoardFolder{}
	for _, b := range board.Folders {
		byFolder[b.Folder] = b
	}
	s.refreshInline(ctx, ref.Project, st.Tip)
	var rows []store.TrunkIndex
	_ = db.Juntas(ctx,
		func(ctx context.Context) error { vm.Halt = s.swarmHaltState(ctx, ref.Project); return nil },
		func(ctx context.Context) error {
			vm.Intents, vm.IntentsUnread = s.swarmIntents(ctx, ref.Project)
			return nil
		},
		func(ctx context.Context) error {
			rows, _ = s.q.ListRecentTrunk(ctx, store.ListRecentTrunkParams{ProjectID: ref.Project.ID, Limit: swarmWindow})
			return nil
		})
	byAgent := map[string][]vrevision.LandRef{}
	counts := map[string]int{}
	var order []string
	for _, row := range rows {
		counts[row.Agent]++
		if _, ok := byAgent[row.Agent]; !ok {
			order = append(order, row.Agent)
		}
		if len(byAgent[row.Agent]) < 3 {
			rec := indexRecord(row.Tx, row.Kind, row.OfTx, row.DeclaredAt)
			byAgent[row.Agent] = append(byAgent[row.Agent], vrevision.LandRef{Tx: rec.Tx, Motive: row.Motive, At: row.LandedAt.Time, State: st.StateOfCtx(ctx, rec)})
		}
	}
	var motives []*string
	for _, lands := range byAgent {
		motives = append(motives, motiveFields(lands, func(l *vrevision.LandRef) *string { return &l.Motive })...)
	}
	s.titleMotives(ctx, ref.Project.ID, motives...)
	busy := map[string]bool{}
	said, loose := vistazo.ByFolder(st.Folders, vm.Vista.Said)
	vm.SaidElsewhere = loose
	var cards []vrevision.SwarmCard
	for _, f := range st.Folders {
		if f.State != "busy" || f.Agent == nil {
			continue
		}
		c := vrevision.SwarmCard{Folder: f.Folder, Agent: *f.Agent, BaseTx: f.BaseTx, Draft: f.DraftTotal, Paths: f.Paths, Photos: f.Photos}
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
			c.Stalled = b.IdleS > int64(c.StalledAfter()/time.Second)
		} else if !c.LastPhoto.IsZero() {
			c.Stalled = time.Since(c.LastPhoto) > c.StalledAfter()
		}
		if f.Reported() {
			c.PresenceV(f.Presence, board.NowMs)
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
		vm.Recent = append(vm.Recent, vrevision.AgentRecent{Agent: a, Busy: busy[a], Lands: counts[a], Last: byAgent[a]})
	}
	return vm, true
}

// swarmIntents son los avisos de «voy a tocar» que aún no vencieron; unread dice que no se pudieron leer. Solo para miembros.
func (s *Server) swarmIntents(ctx context.Context, p store.Project) (live []autoria.Intent, unread bool) {
	live, err := autoria.LiveIntents(ctx, db.Joined{Pool: s.pool}, p.ID, time.Now())
	if err != nil {
		slog.WarnContext(ctx, "web: avisos de intención del enjambre", "proyecto", p.Slug, "error", err)
		return nil, true
	}
	for i := range live {
		live[i].Note = claves.Redact(live[i].Note)
	}
	return live, false
}

// swarmTree arma el árbol de P14 con las carpetas ocupadas. `folders` da `parent_folder` en cada carpeta de subagente:
// las raíces son las que no tienen padre o cuyo padre ya no está ocupado (se marcan `ParentGone`). Devuelve las raíces,
// la más activa primero, y cuántas carpetas son subagentes.
//
// Un padre que espera a subagentes activos no cuenta como parado: lleva rato sin foto porque delegó, no porque se haya
// colgado. Si todos sus hijos están parados, el aviso va en él y en cada hijo.
func swarmTree(cards []vrevision.SwarmCard) ([]vrevision.SwarmCard, int) {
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
	var build func(i int) vrevision.SwarmCard
	build = func(i int) vrevision.SwarmCard {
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
	var out []vrevision.SwarmCard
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
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastSign().After(out[j].LastSign()) })
	slices.SortStableFunc(out, stuckFirst) // quien dice estar atascado, arriba
	return out, subagents
}

// touch avisa al Watcher de que alguien mira el proyecto: sondea rápido unos segundos.
func (s *Server) touch(ref vbase.ProjectRef) {
	if s.vivo.watch != nil {
		s.vivo.watch.Touch(ref.Project.JigdProject)
	}
}
