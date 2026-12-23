package web

import (
	"context"
	"slices"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

const (
	// doneWindow es cuántos eventos recientes del diario se revisan en busca de subagentes terminados (el diario guarda decenas
	// de miles: casi todos son fotos).
	doneWindow = 5000
	doneShown  = 8
)

// subagentsDone son los últimos subagentes terminados, del más reciente al más antiguo. Sin jigd la lista va vacía: la pantalla
// no depende de ella.
func (s *Server) subagentsDone(ctx context.Context, p store.Project) []vrevision.SubDone {
	done, err := memo(s.cache, "children:"+s.llave(ctx, p), 10*time.Second, func() ([]vrevision.SubDone, error) {
		var out []vrevision.SubDone
		err := s.jd.RecentEvents(ctx, p.JigdProject, doneWindow, func(e jigd.Event) {
			if e.Type != "child_finished" {
				return
			}
			d := vrevision.SubDone{Agent: e.Agent, By: e.AgentParent, What: e.Subtask, Length: vbase.FmtDur(e.DurationMs), At: time.UnixMilli(e.TimeUnixMs), Entered: e.Entered, Unlanded: e.Unlanded}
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
