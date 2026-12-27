package vbase

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/analysis"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
)

// navAnalysis añade «Análisis» bajo Seguridad: a quien mantiene el proyecto y a quien ya está en la página.
func navAnalysis(sections []ui.NavSection, base string) []ui.NavSection {
	for i := range sections {
		if sections[i].Key == "seguridad" {
			sections[i].Sub = append(slices.Clone(sections[i].Sub), ui.NavItem{Key: "analisis", Label: textos.BarraAnalisis, Icon: "shield-check", Href: base + "/analisis"})
		}
	}
	return sections
}

// FileHref lleva al archivo (y la línea) tal como estaba en el @N del informe.
func AnalysisFileHref(base string, tx uint64, path string, line int) string {
	href := base + "/archivo/" + RefSeg("", tx) + "/" + EscPath(path)
	if line > 0 {
		href += "#L" + strconv.Itoa(line)
	}
	return href
}

func AnalysisTx(base string, tx uint64) string { return base + "/cambio/" + strconv.FormatUint(tx, 10) }

type LineMark struct {
	Findings      []string `json:"-"` // mensajes, los primeros
	Count         int      `json:"-"`
	Covered, Miss bool     `json:"-"`
}

// FileAnalysis es lo que un archivo enseña de los informes que valen para la versión que se mira.
type FileAnalysis struct {
	Findings  []analysis.Finding
	Total     int // abiertos en el archivo
	Covered   int // líneas cubiertas
	Coverable int
	Stale     []uint64          // @N de informes hechos sobre otro contenido del archivo
	Marks     map[int]*LineMark `json:"-"`
	Unread    bool              // no se pudieron leer los informes
}

func (a *FileAnalysis) Mark(n int) *LineMark {
	m := a.Marks[n]
	if m == nil {
		m = &LineMark{}
		a.Marks[n] = m
	}
	return m
}

// Class son las clases de la línea n (desde 1).
func (a *FileAnalysis) Class(n int) string {
	if a == nil || a.Marks[n] == nil {
		return ""
	}
	m := a.Marks[n]
	var classes []string
	if m.Count > 0 {
		classes = append(classes, "an-res")
	}
	switch {
	case m.Covered:
		classes = append(classes, "an-cubierta")
	case m.Miss:
		classes = append(classes, "an-sin-cubrir")
	}
	return strings.Join(classes, " ")
}

// Label es lo que se dice de la línea n además de su número; vacío si nada. Las marcas no dependen solo del color.
func (a *FileAnalysis) Label(ctx context.Context, n int) string {
	if a == nil || a.Marks[n] == nil {
		return ""
	}
	m := a.Marks[n]
	var parts []string
	switch {
	case m.Covered:
		parts = append(parts, textos.CodigoAnalisisLineaCubierta.T(ctx))
	case m.Miss:
		parts = append(parts, textos.CodigoAnalisisLineaSinCubrir.T(ctx))
	}
	if m.Count > 0 {
		parts = append(parts, textos.CodigoAnalisisNResultados.T(ctx, m.Count)+": "+strings.Join(m.Findings, " · "))
	}
	return strings.Join(parts, ", ")
}

// ChangeAnalysis es lo que un cambio enseña de los informes enviados sobre su @N.
type ChangeAnalysis struct {
	Reports  []analysis.Report
	Findings []analysis.Finding // primero los de archivos que el cambio tocó
	Touched  map[string]bool
	Open     int
	Changed  *ChangedCoverage // cobertura de las líneas añadidas (analisis_cambiado.go)
	Unread   bool             // no se pudieron leer los informes
	// ChangedUnread: los informes sí, la cobertura de lo añadido no.
	ChangedUnread bool
}
