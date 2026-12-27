package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/enclaro"
)

// Herramientas de resultados de análisis (docs/diseno/RESULTADOS-DE-ANALISIS.md), sobre las rutas …/analysis de la API. Todo
// lo que dice un informe lo escribió quien lo envió: va entre las marcas de texto ajeno.

type analysisInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto; solo la organización: en qué proyectos hay algo abierto"`
	Path     string `json:"path,omitempty" jsonschema:"solo ese archivo"`
	Tx       uint64 `json:"tx,omitempty" jsonschema:"los informes de ese @N; sin él, los vigentes"`
	State    string `json:"state,omitempty" jsonschema:"open (por defecto), dismissed o all"`
	Coverage bool   `json:"coverage,omitempty" jsonschema:"true: la cobertura por archivo en vez de los resultados; con path, las líneas sin cubrir"`
	Severity string `json:"severity,omitempty" jsonschema:"solo esa gravedad: critical, high, medium o low"`
	Level    string `json:"level,omitempty" jsonschema:"solo ese nivel: error, warning, note o none"`
	Security bool   `json:"security,omitempty" jsonschema:"true: solo los de seguridad"`
	Tool     string `json:"tool,omitempty" jsonschema:"solo esa herramienta"`
	Changed  bool   `json:"changed,omitempty" jsonschema:"con coverage y tx: solo las líneas que ese @N añadió, con las que quedaron sin cubrir"`
	New      bool   `json:"new,omitempty" jsonschema:"true: solo lo nuevo (lo que no traía el informe anterior; con proposal, lo que no está en el tronco)"`
	Finding  string `json:"finding,omitempty" jsonschema:"id de un resultado: si sigue, está descartado o ya no sale, y su issue (el que hay o el borrador para open_issue)"`
	Cursor   string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	Proposal int    `json:"proposal,omitempty" jsonschema:"número de propuesta: lo enviado sobre su versión actual, resultados y cobertura (path lo filtra)"`
	Range    string `json:"range,omitempty" jsonschema:"@A..@B: solo lo de los archivos que ese rango cambió (no va con tx)"`
	At       uint64 `json:"at,omitempty" jsonschema:"con path: las líneas tal como están en ese @N, siguiendo las que no cambiaron (no va con tx ni range)"`
	// Thresholds: lo que el proyecto pide a las propuestas (analisis_umbrales.go).
	Thresholds bool `json:"thresholds,omitempty" jsonschema:"true: los umbrales que el proyecto pide a las propuestas, en vez de resultados"`
	textInput
	textFromInput
}

type analysisFinding struct {
	ID        string `json:"id"`
	State     string `json:"state"`
	Tx        uint64 `json:"tx"`
	Tool      string `json:"tool"`
	RuleID    string `json:"rule_id"`
	Help      string `json:"help"`
	Level     string `json:"level"`
	Severity  string `json:"severity"`
	Security  bool   `json:"security"`
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Message   string `json:"message"`
	New       bool   `json:"new"`
	Dismissed *struct {
		By     string `json:"by"`
		Reason string `json:"reason"`
		Cause  string `json:"cause"`
	} `json:"dismissed"`
}

type analysisFile struct {
	Tx        uint64   `json:"tx"`
	Path      string   `json:"path"`
	Total     int      `json:"lines_total"`
	Covered   int      `json:"lines_covered"`
	Uncovered [][2]int `json:"uncovered"`
}

func (s *session) analysisResults(ctx context.Context, in analysisInput) (string, error) {
	if org := strings.TrimSpace(in.Project); isOrgName(org) && !strings.Contains(org, ".") {
		return s.orgFindings(ctx, org, in)
	}
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Finding != "" {
		return s.analysisFindingStatus(ctx, base, in)
	}
	if in.Thresholds {
		return s.analysisThresholds(ctx, base, in)
	}
	if in.Proposal > 0 {
		return s.proposalAnalysis(ctx, base, in)
	}
	base += "/analysis"
	t := newText(ctx, in.textInput)
	q := url.Values{"limit": {"30"}}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	if in.Path != "" {
		q.Set("path", in.Path)
	}
	if in.Tx > 0 {
		q.Set("tx", strconv.FormatUint(in.Tx, 10))
	}
	if in.Range != "" {
		q.Set("range", in.Range)
	}
	if in.At > 0 {
		q.Set("at", strconv.FormatUint(in.At, 10))
	}
	if in.Tool != "" {
		q.Set("tool", in.Tool)
	}

	// Lo que se cortó: la lista de líneas sin cubrir de un archivo o los textos de un resultado.
	var rest string
	var from int
	if in.TextFrom != "" {
		if rest, from, err = splitTextFrom(in.TextFrom); err != nil {
			return "", err
		}
		if in.Coverage {
			q.Set("path", rest)
		}
	}

	if in.Coverage {
		if in.Changed {
			q.Set("changed", "true")
		}
		var files page[analysisFile]
		if err := s.get(ctx, base+"/coverage?"+q.Encode(), &files); err != nil {
			return "", err
		}
		if len(files.Data) == 0 {
			t.line("Sin cobertura para eso.")
			return t.finish(), nil
		}
		t.open()
		for _, f := range files.Data {
			t.line("- %s: %d de %d líneas cubiertas (@%d)", t.path(f.Path), f.Covered, f.Total, f.Tx)
			var gaps []string
			for _, g := range f.Uncovered {
				if g[0] == g[1] {
					gaps = append(gaps, strconv.Itoa(g[0]))
				} else {
					gaps = append(gaps, strconv.Itoa(g[0])+"-"+strconv.Itoa(g[1]))
				}
			}
			if rest != "" {
				if t.path(f.Path) == rest || f.Path == rest {
					t.part(strings.Join(gaps, ", "), from, restChunk, rest)
				}
			} else if len(gaps) > 0 {
				all := strings.Join(gaps, ", ")
				t.line("  sin cubrir: %s", clip(all, 2000))
				t.cutHint(len([]rune(all)), 2000, t.path(f.Path))
			}
		}
		t.close()
		depMore(t, files.Next)
		return t.finish(), nil
	}

	if in.State != "" {
		q.Set("state", in.State)
	}
	if in.Severity != "" {
		q.Set("severity", in.Severity)
	}
	if in.Level != "" {
		q.Set("level", in.Level)
	}
	if in.Security {
		q.Set("security", "true")
	}
	if in.New {
		q.Set("new", "true")
	}
	var found page[analysisFinding]
	if err := s.get(ctx, base+"/findings?"+q.Encode(), &found); err != nil {
		return "", err
	}
	if rest != "" {
		for pages := 0; pages < 100; pages++ {
			for _, f := range found.Data {
				if f.ID != rest {
					continue
				}
				whole := f.Message
				if f.Help != "" {
					whole += "\n\nRegla: " + f.Help
				}
				if d := f.Dismissed; d != nil {
					whole += "\n\nDescartado por " + d.By + " (" + enclaro.Causa(d.Cause) + "): " + d.Reason
				}
				t.line("Resultado %s, desde el carácter %d:", t.inline(f.ID, 40), from)
				t.open()
				t.longCode(whole, from, restChunk, rest)
				t.close()
				return t.finish(), nil
			}
			if found.Next == "" {
				break
			}
			q.Set("cursor", found.Next)
			found = page[analysisFinding]{}
			s.drop()
			if err := s.get(ctx, base+"/findings?"+q.Encode(), &found); err != nil {
				return "", err
			}
		}
		return "", errors.New("con esos filtros no hay ningún resultado con ese id: repite los de la llamada que dio el aviso")
	}
	if len(found.Data) == 0 {
		t.line("Ningún resultado.")
		if in.Cursor == "" && found.Next == "" && in.Range == "" {
			s.noSARIF(ctx, t, base, in.Tx)
		}
		depMore(t, found.Next)
		return t.finish(), nil
	}
	t.open()
	for _, f := range found.Data {
		severity := f.Severity
		if severity == "" {
			severity = f.Level
		}
		where := "sin archivo"
		if f.Path != "" {
			where = t.path(f.Path) + ":" + strconv.Itoa(f.Line)
		}
		state := t.inline(enClaro(f.State), 20)
		if f.Security {
			state += ", de seguridad"
		}
		if f.New {
			state += ", nuevo en su último informe"
		}
		t.line("- [%s] %s (@%d) · %s %s · resultado %s (%s)", t.inline(severity, 20), where, f.Tx, t.inline(f.Tool, 80),
			t.inline(f.RuleID, 200), t.inline(f.ID, 40), state)
		t.line("  %s", t.inline(f.Message, 600))
		if f.Help != "" {
			t.line("  regla: %s", t.inline(f.Help, 300))
		}
		if d := f.Dismissed; d != nil {
			t.line("  descartado por %s (%s): %s", orDash(t.inline(d.By, 80)), t.inline(enclaro.Causa(d.Cause), 40), t.inline(d.Reason, 500))
		}
		if len([]rune(f.Message)) > 600 || len([]rune(f.Help)) > 300 {
			t.line("  [cortado: el resultado entero con text_from=%q]", t.inline(f.ID, 40)+"@0")
		}
	}
	t.close()
	if in.State == "" || in.State == "open" {
		t.line("Se arreglan cambiando el código; finding=<id> dice si quedó cerrado. Descartar lo decide quien mantiene: %s/analisis", s.projectPage(in.Project))
	}
	depMore(t, found.Next)
	return t.finish(), nil
}

// analysisFindingStatus es en qué quedó un resultado y su issue: GET …/analysis/findings/{id}.
func (s *session) analysisFindingStatus(ctx context.Context, base string, in analysisInput) (string, error) {
	id := strings.TrimSpace(in.Finding)
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/?#%") {
		return "", errors.New("«finding» es el id que sale en analysis_results")
	}
	var x struct {
		Status    string           `json:"status"`
		Tool      string           `json:"tool"`
		RuleID    string           `json:"rule_id"`
		Path      string           `json:"path"`
		CheckedTx uint64           `json:"checked_tx"`
		Current   *analysisFinding `json:"current"`
		Issue     struct {
			Existing []struct {
				Number int    `json:"number"`
				Title  string `json:"title"`
				State  string `json:"state"`
				URL    string `json:"url"`
			} `json:"existing"`
			Title   string `json:"title"`
			Body    string `json:"body"`
			Refused string `json:"refused"`
		} `json:"issue"`
	}
	if err := s.get(ctx, base+"/analysis/findings/"+url.PathEscape(id), &x); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	switch x.Status {
	case "fixed":
		if x.CheckedTx == 0 {
			t.line("Ya no hay informe vigente de su herramienta: no se puede saber si quedó arreglado.")
		} else {
			t.line("Ya no sale: el informe vigente, de @%d, no lo trae (arreglado, o el archivo cambió de nombre).", x.CheckedTx)
		}
	case "dismissed":
		t.line("Está descartado (informe vigente de @%d).", x.CheckedTx)
	default:
		t.line("Sigue abierto en el informe vigente, de @%d.", x.CheckedTx)
		t.line("Un arreglo posterior a @%d no cuenta hasta que llegue un informe nuevo: corre la herramienta sobre el tronco y envíalo con upload_analysis (o espera al de tu CI) y repite este finding.", x.CheckedTx)
		t.line("Si no hay que arreglarlo, lo decide quien mantiene el proyecto: %s/analisis", s.projectPage(in.Project))
	}
	t.open()
	t.line("%s %s en %s", t.inline(x.Tool, 80), t.inline(x.RuleID, 200), t.path(x.Path))
	if f := x.Current; f != nil {
		t.line("línea %d, resultado %s: %s", f.Line, t.inline(f.ID, 40), t.inline(f.Message, 1000))
		if f.Help != "" {
			t.line("regla: %s", t.inline(f.Help, 1000))
		}
		if d := f.Dismissed; d != nil {
			t.line("descartado por %s (%s): %s", orDash(t.inline(d.By, 80)), t.inline(enclaro.Causa(d.Cause), 40), t.inline(d.Reason, 500))
		}
	}
	for _, i := range x.Issue.Existing {
		t.line("Ya hay un issue: #%d (%s) %s %s", i.Number, t.inline(enClaro(i.State), 20), t.inline(i.Title, 200), t.inline(i.URL, 300))
	}
	if x.Issue.Body != "" {
		t.line("No hay issue. Para abrirlo, open_issue con este title y este body (la última línea evita duplicarlo):")
		t.line("title: %s", t.inline(x.Issue.Title, 200))
		t.line("body:")
		t.code(x.Issue.Body, restChunk)
	}
	t.close()
	if x.Issue.Refused != "" && len(x.Issue.Existing) == 0 {
		t.line("Sin borrador de issue: %s", t.inline(x.Issue.Refused, 400))
	}
	return t.finish(), nil
}

// noSARIF avisa de que no hay ningún SARIF donde se miró: una lista vacía no dice entonces que esté limpio.
func (s *session) noSARIF(ctx context.Context, t *text, base string, tx uint64) {
	q := url.Values{"limit": {"100"}}
	if tx > 0 {
		q.Set("tx", strconv.FormatUint(tx, 10))
	}
	var reports page[struct {
		Kind string `json:"kind"`
	}]
	s.drop()
	if err := s.get(ctx, base+"/reports?"+q.Encode(), &reports); err != nil {
		t.line("No se pudo mirar si se envió algún SARIF: que no salga nada no quiere decir que esté limpio.")
		return
	}
	if reports.Next != "" {
		return
	}
	for _, r := range reports.Data {
		if r.Kind == "sarif" {
			return
		}
	}
	if tx > 0 {
		t.line("No se envió ningún SARIF de @%d: que no salga nada no dice nada de ese cambio.", tx)
		return
	}
	t.line("El proyecto no tiene ningún SARIF enviado: que no salga nada no dice que esté limpio.")
}

// orgFindings es en qué proyectos de una organización hay algo abierto: GET /api/v1/orgs/{org}/open-findings.
func (s *session) orgFindings(ctx context.Context, org string, in analysisInput) (string, error) {
	if in.Finding != "" || in.Severity != "" || in.Level != "" || in.Security || in.Tool != "" || in.New ||
		in.Path != "" || in.Tx > 0 || in.State != "" || in.Coverage || in.Proposal > 0 || in.Range != "" || in.At > 0 || in.Thresholds || in.TextFrom != "" {
		return "", errors.New("de una organización solo sale en qué proyectos hay algo abierto: para filtrar di organización/proyecto")
	}
	q := url.Values{"limit": {"50"}}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	var found page[struct {
		Project  string `json:"project"`
		Analysis int    `json:"analysis"`
		Critical int    `json:"analysis_critical"`
		High     int    `json:"analysis_high"`
		Secrets  int    `json:"secrets"`
		Alerts   int    `json:"dependency_alerts"`
		Grave    int    `json:"dependency_grave"`
		Partial  bool   `json:"partial"`
	}]
	if err := s.get(ctx, "/api/v1/orgs/"+url.PathEscape(org)+"/open-findings?"+q.Encode(), &found); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(found.Data) == 0 && found.Next == "" {
		t.line("Nada abierto en los proyectos en los que puedes entrar cambios. Un proyecto al que no se envían informes no tiene resultados de análisis.")
		return t.finish(), nil
	}
	for _, p := range found.Data {
		t.line("- %s: %d de análisis (%d críticos, %d altos) · %d claves filtradas · %d avisos de dependencias (%d críticos o altos)",
			t.inline(p.Project, 200), p.Analysis, p.Critical, p.High, p.Secrets, p.Alerts, p.Grave)
		if p.Partial {
			t.line("  los avisos de dependencias pueden ser más: se llegó al tope de la página")
		}
	}
	if len(found.Data) > 0 {
		t.line("El detalle de cada uno: analysis_results, leaked_secrets y dependencies con ese proyecto.")
	}
	depMore(t, found.Next)
	return t.finish(), nil
}

type analysisTriageInput struct {
	Project  string   `json:"project" jsonschema:"org/proyecto"`
	Finding  string   `json:"finding,omitempty" jsonschema:"id del resultado, tal como sale en analysis_results"`
	Findings []string `json:"findings,omitempty" jsonschema:"con dismiss: varios ids a la vez (hasta 100), en vez de finding; o todos o ninguno"`
	Action   string   `json:"action" jsonschema:"dismiss (descartar) o reopen (reabrir)"`
	Reason   string   `json:"reason,omitempty" jsonschema:"con dismiss: por qué no hay que arreglarlo, hasta 500 caracteres"`
	Cause    string   `json:"cause,omitempty" jsonschema:"con dismiss: false_positive, wont_fix, used_in_tests, accepted_risk u other (por defecto)"`
}

func (s *session) triageAnalysisFinding(ctx context.Context, in analysisTriageInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if len(in.Findings) > 0 {
		return s.dismissAnalysisMany(ctx, base, in)
	}
	id := strings.TrimSpace(in.Finding)
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/?#%") {
		return "", errors.New("«finding» es el id que sale en analysis_results")
	}
	path := base + "/analysis/findings/" + url.PathEscape(id)
	switch in.Action {
	case "dismiss":
		if strings.TrimSpace(in.Reason) == "" {
			return "", errors.New("descartar pide «reason»")
		}
		if err := s.post(ctx, path+"/dismiss", map[string]string{"reason": in.Reason, "cause": in.Cause}, nil); err != nil {
			return "", s.personDecides(err, in.Project, "analisis")
		}
		return s.dice("Resultado descartado. Queda con tu motivo y en la auditoría."), nil
	case "reopen":
		if err := s.post(ctx, path+"/reopen", nil, nil); err != nil {
			return "", s.personDecides(err, in.Project, "analisis")
		}
		return s.dice("Resultado reabierto."), nil
	}
	return "", errors.New("«action» es dismiss o reopen")
}

func (s *session) dismissAnalysisMany(ctx context.Context, base string, in analysisTriageInput) (string, error) {
	if in.Action != "dismiss" || in.Finding != "" {
		return "", errors.New("«findings» solo va con dismiss y sin «finding»")
	}
	if strings.TrimSpace(in.Reason) == "" {
		return "", errors.New("descartar pide «reason»")
	}
	var out struct {
		Dismissed int `json:"dismissed"`
	}
	body := map[string]any{"ids": in.Findings, "reason": in.Reason, "cause": in.Cause}
	if err := s.post(ctx, base+"/analysis/findings/dismiss", body, &out); err != nil {
		return "", s.personDecides(err, in.Project, "analisis")
	}
	return fmt.Sprintf("Descartados %d resultados. Quedan con tu motivo y en la auditoría.", out.Dismissed), nil
}
