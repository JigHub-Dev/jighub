package web

import (
	"bytes"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/estadisticas"
	"jighub/internal/store"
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
		s.fail(w, r, http.StatusForbidden, "Solo para miembros", "Las métricas de revisión son de los miembros del proyecto.")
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

// revisionFilas pone el total antes de cada clase de autor.
func revisionFilas(r estadisticas.Revision) []estadisticas.GrupoRevision {
	return append([]estadisticas.GrupoRevision{r.Total}, r.Grupos...)
}

// esperaTexto es la mediana y el percentil 90 de una espera con de cuántos sale.
func esperaTexto(e estadisticas.Espera) string {
	if e.N == 0 {
		return "sin datos"
	}
	return fmtDur(e.Mediana.Milliseconds()) + ", p90 " + fmtDur(e.P90.Milliseconds()) + " (" + strconv.Itoa(e.N) + ")"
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

// turnoTexto dice a quién se espera y desde hace cuánto.
func turnoTexto(t estadisticas.Turno, ahora time.Time) string {
	var s string
	switch t.Papel {
	case estadisticas.EsperaZona:
		s = "Aprobación de una zona protegida"
	case estadisticas.EsperaAutor:
		s = "Cambios de " + t.Cuenta
	case estadisticas.EsperaRevisor:
		s = "Revisión de " + t.Cuenta
	case estadisticas.EsperaUnir:
		s = "Que alguien la una"
	default:
		s = "Que alguien la revise"
	}
	if t.Cuenta != "" && t.Clase == estadisticas.DeAgente {
		s += " (agente)"
	}
	return s + ", hace " + fmtDur(ahora.Sub(t.Desde).Milliseconds())
}
