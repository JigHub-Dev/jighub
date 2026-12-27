package web

// Las marcas de análisis en la pestaña «Archivos» de un cambio (web/src/islands/diff.jsx) y borrar un informe. Qué líneas se
// marcan sale de la misma cuenta que la vista de archivo (loadFileAnalysis), con los mismos permisos.

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

const (
	// analysisDiffLines es hasta qué línea se marca en un diff: un informe no hace crecer la respuesta sin fin.
	analysisDiffLines = 20_000
	// analysisDiffLabel son las letras que se dicen de una línea como mucho (y de cada mensaje bajo ella).
	analysisDiffLabel = 300
	// analysisDiffPerLine son los resultados que se cuentan bajo una línea como mucho. Los de un archivo ya vienen topados
	// (analysisFileShown) y la isla solo pide los del archivo que se mira.
	analysisDiffPerLine = 5
)

type diffMark struct {
	Class string `json:"c"`
	Label string `json:"t"`
	// Results son posiciones en diffAnalysisJSON.Results: un resultado de varias líneas no repite su texto en cada una.
	Results []int `json:"r,omitempty"`
}

// diffResult es lo que se lee bajo una línea. Todo viene del informe: la isla lo pinta como texto.
type diffResult struct {
	Tool     string `json:"tool"`
	Rule     string `json:"rule"`
	Severity string `json:"severity"` // la etiqueta de analysisBadge
	Tone     string `json:"tone"`     // peligro | aviso | info | neutro
	Message  string `json:"message"`
}

type diffAnalysisJSON struct {
	Lines   map[string]diffMark `json:"lines"`
	Results []diffResult        `json:"results,omitempty"`
}

// analysisDiffHref es la dirección de las marcas del cambio de base; vacía si no se pueden ver o no hay informes, y entonces
// la isla no pide nada.
func (s *Server) analysisDiffHref(ctx context.Context, ref vbase.ProjectRef, u *store.User, base string) string {
	if ref.Trunk != "" || !s.analysisMay(ctx, u, ref) {
		return ""
	}
	all, err := s.analysis.Reports(ctx, ref.Project.ID)
	if err != nil {
		slog.ErrorContext(ctx, "análisis: no se pudo mirar si hay informes", "proyecto", ref.Project.Slug, "error", err)
		return ""
	}
	if len(all) == 0 {
		return ""
	}
	return base + "/analisis.json"
}

// analysisDiffJSON son las líneas marcadas de un archivo tal como queda en ese @N.
func (s *Server) analysisDiffJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	tx, ok := parseTx(r)
	if !ok {
		tx = 0
	}
	s.analysisDiffAt(w, r, ref, u, tx)
}

// analysisRangeJSON son las del diff de un rango de principal: su lado nuevo es el archivo tal como queda en el @N de arriba.
func (s *Server) analysisRangeJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	trunk, a, b, ok := parseRangeT(r.PathValue("range"))
	if ok && trunk == "" && a < b {
		// Sin mirar el tronco, un @N que aún no existe dejaría en memoria el contenido de la punta con ese número.
		if st, err := s.loadStatus(r.Context(), ref.Project); err == nil && b <= st.Tip {
			s.analysisDiffAt(w, r, ref, u, b)
			return
		}
	}
	s.analysisDiffAt(w, r, ref, u, 0)
}

// analysisDiffAt contesta las marcas del archivo pedido tal como está en tx; con tx 0 no hay nada que marcar.
func (s *Server) analysisDiffAt(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, tx uint64) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "private, no-store")
	if tx == 0 || ref.Trunk != "" || !s.analysisMay(ctx, u, ref) {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.RevisionAgentesMarcasNoVisibles.T(ctx)})
		return
	}
	rel, err := cleanPath(r.URL.Query().Get("archivo"))
	if err != nil || rel == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.RevisionAgentesMarcasRutaInvalida.T(ctx)})
		return
	}
	info, err := s.catMemo(ctx, ref.Project, tx, rel)
	if jigd.IsNotFound(err) { // borrado en este cambio: no queda línea que marcar
		s.writeJSON(w, http.StatusOK, analysisDiffMarks(ctx, nil))
		return
	}
	if err != nil {
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": jigd.PlainIn(r.Context(), err)})
		return
	}
	a, err := s.loadFileAnalysis(ctx, ref.Project, tx, rel, info.Hash, analysisDiffLines)
	if err != nil {
		slog.ErrorContext(ctx, "análisis: no se pudo marcar el diff", "proyecto", ref.Project.Slug, "error", err)
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": textos.RevisionAgentesMarcasNoLeimos.T(ctx)})
		return
	}
	s.writeJSON(w, http.StatusOK, analysisDiffMarks(ctx, a))
}

// analysisDiffMarks es lo que la isla pinta de a; con nil, ninguna marca.
func analysisDiffMarks(ctx context.Context, a *vbase.FileAnalysis) diffAnalysisJSON {
	out := diffAnalysisJSON{Lines: map[string]diffMark{}}
	if a != nil {
		for n := range a.Marks {
			out.Lines[strconv.Itoa(n)] = diffMark{Class: a.Class(n), Label: shortLabel(a.Label(ctx, n))}
		}
		// a.Findings son los de este contenido y los seguidos desde otro, ya en sus líneas de aquí (loadFileAnalysis).
		for _, f := range a.Findings {
			used := false
			for n := f.Line; n > 0 && n <= f.EndLine && n <= analysisDiffLines && n < f.Line+vcodigo.AnalysisMarkSpan; n++ {
				key := strconv.Itoa(n)
				m, ok := out.Lines[key]
				if !ok || len(m.Results) >= analysisDiffPerLine {
					continue
				}
				m.Results = append(m.Results, len(out.Results))
				out.Lines[key], used = m, true
			}
			if used {
				tone, severity := vcodigo.AnalysisBadge(f)
				out.Results = append(out.Results, diffResult{Tool: f.Tool, Rule: f.RuleID, Severity: severity.T(ctx), Tone: tone, Message: shortLabel(f.Message)})
			}
		}
	}
	return out
}

// shortLabel recorta lo que se dice de una línea sin partir una letra.
func shortLabel(s string) string {
	if utf8.RuneCountInString(s) <= analysisDiffLabel {
		return s
	}
	return string([]rune(s)[:analysisDiffLabel]) + "…"
}

// analysisReportDelete borra un informe enviado por error. Sus descartes se quedan.
func (s *Server) analysisReportDelete(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	s.analysisTriage(w, r, ref, "analisis-borrado", func(ctx context.Context, id uuid.UUID) error {
		return s.analysis.DeleteReport(ctx, ref.Project, id, actorOf(&u), clientIP(r))
	})
}
