package web

import (
	"bytes"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/estadisticas"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// El panel «Revisión» de Estadísticas y su CSV: solo para miembros y solo de principal.

// revisionDe calcula las métricas de revisión y las recuerda un minuto.
func (s *Server) revisionDe(r *http.Request, p store.Project, dias int) (estadisticas.Revision, error) {
	return memo(s.cache, fmt.Sprintf("estad-rev:%s:%d", p.ID, dias), estadisticas.Vigencia, func() (estadisticas.Revision, error) {
		return estadisticas.CargarRevision(r.Context(), s.q, p.ID, estadisticas.Desde(time.Now(), dias))
	})
}

func (s *Server) revisionCSV(w http.ResponseWriter, r *http.Request, p store.Project, dias int, miembro bool) {
	if !miembro {
		s.fail(w, r, http.StatusForbidden, textos.RevisionUnionEstSoloMiembros.T(r.Context()), textos.RevisionUnionEstSonDeMiembros.T(r.Context()))
		return
	}
	rv, err := s.revisionDe(r, p, dias)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	var b bytes.Buffer
	if err := estadisticas.EscribirRevisionCSV(&b, rv); err != nil {
		s.jigdFail(w, r, err)
		return
	}
	estadisticas.ServirRevisionCSV(w, p.Slug+"-"+strconv.Itoa(dias)+"d", b.Bytes(), rv.Recortado, time.Now())
}

// esperandoDe son las propuestas que más llevan esperando, recordadas un minuto como las métricas.
func (s *Server) esperandoDe(r *http.Request, p store.Project) (estadisticas.Esperando, error) {
	return memo(s.cache, "estad-esp:"+p.ID.String(), estadisticas.Vigencia, func() (estadisticas.Esperando, error) {
		need := 0
		if s.props != nil {
			set, err := s.props.ReviewSettings(r.Context(), p)
			if err != nil {
				return estadisticas.Esperando{}, err
			}
			need = set.Need()
		}
		return estadisticas.CargarEsperando(r.Context(), s.q, p.ID, need)
	})
}
