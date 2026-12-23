package vcodigo

import (
	"github.com/google/uuid"
	"jighub/internal/analysis"
	"jighub/internal/web/vistas/vbase"
	"net/url"
	"strconv"
	"strings"
)

const (
	AnalysisShown      = 200 // resultados que pinta la página; el resto sale por la API
	AnalysisFileShown  = 100 // en un archivo
	AnalysisPanelShown = 30  // en un cambio
	AnalysisWorst      = 100 // archivos con menos cobertura
	AnalysisMarkSpan   = 200 // líneas que marca como mucho un resultado
	AnalysisTrendShown = 20  // informes por herramienta en la evolución
)

// AnalysisVM es el dato de la página.
type AnalysisVM struct {
	vbase.Page
	CanTriage         bool
	Following         bool // pidió los avisos de cambios (analysis/seguir.go)
	Trends            []analysis.Trend
	PublicURL         string // para escribir enlaces enteros
	Pick              AnalysisPick
	New               map[uuid.UUID]bool // abiertos que no estaban en el informe anterior de su herramienta
	Tools             []string           // las que tienen un SARIF vigente
	File              string             // solo ese archivo
	Reports           []analysis.Report
	Open, Dismissed   []analysis.Finding
	NOpen, NDismissed int
	Tests             *vbase.ProjectTestsVM // pruebas inestables y lentas (resultados_pruebas.go)
	Coverage          []analysis.File       // los que más líneas dejan sin cubrir
}

// analysisWhere dice dónde está un resultado.
func analysisWhere(f analysis.Finding) string {
	switch {
	case f.Path == "":
		return "sin archivo"
	case f.Line == 0:
		return f.Path
	}
	return f.Path + ":" + strconv.Itoa(f.Line)
}

func AnalysisBadge(f analysis.Finding) (kind, label string) {
	switch f.Severity {
	case "critical":
		return "peligro", "Crítica"
	case "high":
		return "peligro", "Alta"
	case "medium":
		return "aviso", "Media"
	case "low":
		return "info", "Baja"
	}
	switch f.Level {
	case "error":
		return "peligro", "Error"
	case "warning":
		return "aviso", "Aviso"
	case "note":
		return "info", "Nota"
	}
	return "neutro", "Sin nivel"
}

func AnalysisPercent(covered, total int64) string {
	if total <= 0 {
		return "sin líneas"
	}
	return strconv.FormatInt(covered*100/total, 10) + " %"
}

// analysisIssueMessage es lo más que se copia de un mensaje al cuerpo de un issue: va en la dirección del formulario.
const analysisIssueMessage = 1500

// analysisIssueHref es el formulario de issue nuevo ya escrito con un resultado; vacía si no se ofrece. Los de seguridad no: un
// issue lo lee cualquiera que lea el proyecto, y los resultados solo quien puede entrar cambios. El mensaje viene del informe y
// va entre vallas, donde no menciona, no enlaza y no cita.
func AnalysisIssueHrefV(public, base string, f analysis.Finding) string {
	if f.Security || f.DismissedAt != nil {
		return ""
	}
	rule := f.RuleID
	if rule == "" {
		rule = f.Tool
	}
	title := []rune(rule + " en " + analysisWhere(f))
	if len(title) > 120 {
		title = append(title[:119], '…')
	}
	message := []rune(f.Message)
	if len(message) > analysisIssueMessage {
		message = append(message[:analysisIssueMessage-1], '…')
	}
	fence := "```"
	for strings.Contains(string(message), fence) {
		fence += "`"
	}
	body := "Resultado de un análisis en " + vbase.TxRef(f.Tx) + ".\n\n" + fence + "text\n" + string(message) + "\n" + fence + "\n"
	if f.Path != "" {
		link := public + vbase.AnalysisFileHref(base, f.Tx, f.Path, f.Line)
		if u, err := url.Parse(public); err != nil || !DottedHost.MatchString(u.Host) {
			link = "<" + link + ">"
		}
		body += "\n" + link + "\n"
	}
	return base + "/issues/nuevo?" + url.Values{"titulo": {string(title)}, "cuerpo": {body}}.Encode()
}

// AnalysisPick es con qué se acotan las listas de resultados de la página; vacío, todos.
type AnalysisPick struct {
	Tool, Severity, Level string
	Security              bool
}

// Any dice si se está acotando.
func (p AnalysisPick) Any() bool { return p != AnalysisPick{} }
