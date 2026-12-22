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
func (s *Server) analysisDiffHref(ctx context.Context, ref ProjectRef, u *store.User, base string) string {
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
func (s *Server) analysisDiffJSON(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "private, no-store")
	tx, ok := parseTx(r)
	if !ok || ref.Trunk != "" || !s.analysisMay(ctx, u, ref) {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": "No hay marcas de análisis que puedas ver aquí."})
		return
	}
	rel, err := cleanPath(r.URL.Query().Get("archivo"))
	if err != nil || rel == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ruta inválida"})
		return
	}
	out := diffAnalysisJSON{Lines: map[string]diffMark{}}
	info, err := s.catMemo(ctx, ref.Project, tx, rel)
	if jigd.IsNotFound(err) { // borrado en este cambio: no queda línea que marcar
		s.writeJSON(w, http.StatusOK, out)
		return
	}
	if err != nil {
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": jigd.Plain(err)})
		return
	}
	a, err := s.loadFileAnalysis(ctx, ref.Project, tx, rel, info.Hash, analysisDiffLines)
	if err != nil {
		slog.ErrorContext(ctx, "análisis: no se pudo marcar el diff", "proyecto", ref.Project.Slug, "error", err)
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "No pudimos leer los resultados."})
		return
	}
	if a != nil {
		for n := range a.marks {
			out.Lines[strconv.Itoa(n)] = diffMark{Class: a.Class(n), Label: shortLabel(a.Label(n))}
		}
		// a.Findings ya son solo los de informes hechos sobre este mismo contenido (loadFileAnalysis).
		for _, f := range a.Findings {
			used := false
			for n := f.Line; n > 0 && n <= f.EndLine && n <= analysisDiffLines && n < f.Line+analysisMarkSpan; n++ {
				key := strconv.Itoa(n)
				m, ok := out.Lines[key]
				if !ok || len(m.Results) >= analysisDiffPerLine {
					continue
				}
				m.Results = append(m.Results, len(out.Results))
				out.Lines[key], used = m, true
			}
			if used {
				tone, severity := analysisBadge(f)
				out.Results = append(out.Results, diffResult{Tool: f.Tool, Rule: f.RuleID, Severity: severity, Tone: tone, Message: shortLabel(f.Message)})
			}
		}
	}
	s.writeJSON(w, http.StatusOK, out)
}

// shortLabel recorta lo que se dice de una línea sin partir una letra.
func shortLabel(s string) string {
	if utf8.RuneCountInString(s) <= analysisDiffLabel {
		return s
	}
	return string([]rune(s)[:analysisDiffLabel]) + "…"
}

// analysisReportDelete borra un informe enviado por error. Sus descartes se quedan.
func (s *Server) analysisReportDelete(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	s.analysisTriage(w, r, ref, "analisis-borrado", func(ctx context.Context, id uuid.UUID) error {
		return s.analysis.DeleteReport(ctx, ref.Project, id, actorOf(&u), clientIP(r))
	})
}
