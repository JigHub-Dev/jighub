package web

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// loadCoverage dice cómo cubrió el verificador un @N (`tests`, P4.5). La posición cambia con las corridas, así que se guarda poco.
func (s *Server) loadCoverage(ctx context.Context, p store.Project, tx uint64) (jigd.Coverage, error) {
	return memo(s.cache, "cov:"+s.llave(ctx, p)+":"+strconv.FormatUint(tx, 10), 10*time.Second, func() (jigd.Coverage, error) {
		return s.jd.Tests(ctx, p.JigdProject, tx)
	})
}

// changeRunLog es el final del registro de la corrida que juzgó a tx, como en `…/verification/why?change=N`; nil si no hay o
// jig ya no lo guarda. Quién lo ve (solo miembros) lo decide quien llama.
func (s *Server) changeRunLog(r *http.Request, p store.Project, tx uint64) *jigd.RunLog {
	ctx := r.Context()
	cov, err := s.loadCoverage(ctx, p, tx)
	if err == nil && cov.FailedIn != nil {
		var l *jigd.RunLog
		if l, err = s.jd.RunLog(ctx, p.JigdProject, cov.FailedIn.RunID, jigd.RunLogShown); err == nil {
			return l
		}
	}
	if err != nil {
		s.logErr(r, err)
	}
	return nil
}

func (s *Server) changeTests(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	s.changePage(w, r, ref, u, "pruebas")
}

// coveredByGreen: jig responde `after_green` hasta para cambios que el verde ya incluye cuando no conserva las corridas
// (PETICIONES-A-JIG J5). El verde del tronco manda, como en la cabecera del cambio y en el resumen.
func coveredByGreen(c jigd.Coverage, st *vbase.Status) jigd.Coverage {
	// Lo que jig da por revertido y volvió (se revirtió su reversión) no lo está.
	if st != nil && st.Restored[c.Tx] {
		c.RevertedBy = nil
		if c.Position == "reverted" {
			c.Position = "after_green"
		}
	} else if st != nil && st.Reverts[c.Tx] != 0 && c.RevertedBy != nil {
		by := st.Reverts[c.Tx]
		c.RevertedBy = &by
	}
	if st != nil && c.Position == "after_green" && c.FailedIn == nil && c.Tx <= st.Green {
		c.Position = "before_green"
	}
	return c
}
