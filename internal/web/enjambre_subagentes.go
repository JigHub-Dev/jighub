package web

import (
	"context"
	"slices"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

const (
	// doneWindow es cuántos eventos recientes del diario se revisan en busca de subagentes terminados (el diario guarda decenas
	// de miles: casi todos son fotos).
	doneWindow = 5000
	doneShown  = 8
)

// SubDone es un subagente que ya terminó (`child_finished`): quién lo lanzó, cuánto duró y qué dejó.
type SubDone struct {
	Agent    string
	By       string // el agente que lo lanzó o, si jig no lo sabe, la carpeta del padre
	What     string // la subtarea o, sin ella, la tarea
	Length   string
	At       time.Time
	Entered  []uint64
	Unlanded int // archivos que se quedaron sin entrar
}

// subagentsDone son los últimos subagentes terminados, del más reciente al más antiguo. Sin jigd la lista va vacía: la pantalla
// no depende de ella.
func (s *Server) subagentsDone(ctx context.Context, p store.Project) []SubDone {
	done, err := memo(s.cache, "children:"+jigKey(p), 10*time.Second, func() ([]SubDone, error) {
		var out []SubDone
		err := s.jd.RecentEvents(ctx, p.JigdProject, doneWindow, func(e jigd.Event) {
			if e.Type != "child_finished" {
				return
			}
			d := SubDone{Agent: e.Agent, By: e.AgentParent, What: e.Subtask, Length: fmtDur(e.DurationMs), At: time.UnixMilli(e.TimeUnixMs), Entered: e.Entered, Unlanded: e.Unlanded}
			if d.By == "" {
				d.By = e.ParentFolder
			}
			if d.What == "" {
				d.What = e.Task
			}
			out = append(out, d)
		})
		slices.Reverse(out)
		return out[:min(len(out), doneShown)], err
	})
	if err != nil {
		return nil
	}
	return done
}
