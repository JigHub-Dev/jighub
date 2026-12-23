package web

// Resultados de análisis (internal/analysis, docs/diseno/RESULTADOS-DE-ANALISIS.md): la página del proyecto, las marcas en
// un archivo y el panel de un cambio. Todo pide poder entrar cambios, aunque el proyecto sea público; descartar y reabrir,
// mantenerlo. Los informes se envían por la API.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/analysis"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/udiff"
	"jighub/internal/web/ui"
)

const (
	analysisShown      = 200 // resultados que pinta la página; el resto sale por la API
	analysisFileShown  = 100 // en un archivo
	analysisPanelShown = 30  // en un cambio
	analysisWorst      = 100 // archivos con menos cobertura
	analysisMarkSpan   = 200 // líneas que marca como mucho un resultado
	analysisTrendShown = 20  // informes por herramienta en la evolución
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/analisis", s.project(s.analysisPage))
		p.HandleFunc("POST /{org}/{proj}/analisis/avisos", s.project(s.writer(authz.ProjectLand, s.analysisFollow)))
		p.HandleFunc("POST /{org}/{proj}/analisis/descartar", s.project(s.writer(authz.ProjectSettings, s.analysisDismissMany)))
		p.HandleFunc("POST /{org}/{proj}/analisis/{id}/descartar", s.project(s.writer(authz.ProjectSettings, s.analysisDismiss)))
		p.HandleFunc("POST /{org}/{proj}/analisis/{id}/reabrir", s.project(s.writer(authz.ProjectSettings, s.analysisReopen)))
		p.HandleFunc("POST /{org}/{proj}/analisis/informes/{id}/borrar", s.project(s.writer(authz.ProjectSettings, s.analysisReportDelete)))
		p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/analisis.json", s.project(s.analysisDiffJSON))
		p.HandleFunc("GET /{org}/{proj}/diff-rango/{range}/analisis.json", s.project(s.analysisRangeJSON))
		p.HandleFunc("GET /{org}/{proj}/propuestas/{n}/analisis/{v}", s.project(s.propAnalysisJSON))
	})
	auditLabels[audit.AnalysisDismissed] = "Descartó un resultado de análisis"
	auditLabels[audit.AnalysisReopened] = "Reabrió un resultado de análisis"
	auditLabels[audit.AnalysisReportDeleted] = "Borró un informe de análisis"
	auditLabels[audit.AnalysisReportRestored] = "Sacó de la papelera un informe de análisis"
	flashTexts["analisis-descarte"] = [2]string{"ok", "Resultado descartado."}
	flashTexts["analisis-reabierto"] = [2]string{"ok", "Resultado reabierto."}
	flashTexts["analisis-motivo"] = [2]string{"aviso", "Escribe el motivo, de hasta 500 caracteres."}
	flashTexts["analisis-estado"] = [2]string{"aviso", "Eso ya estaba así o ya no está: esto es lo que hay ahora."}
	flashTexts["analisis-tope"] = [2]string{"aviso", "El proyecto llegó al tope de resultados descartados."}
	flashTexts["analisis-borrado"] = [2]string{"ok", "Informe borrado."}
}

// navAnalysis añade «Análisis» bajo Seguridad: a quien mantiene el proyecto y a quien ya está en la página.
func navAnalysis(sections []ui.NavSection, base string) []ui.NavSection {
	for i := range sections {
		if sections[i].Key == "seguridad" {
			sections[i].Sub = append(slices.Clone(sections[i].Sub), ui.NavItem{Key: "analisis", Label: "Análisis", Icon: "shield-check", Href: base + "/analisis"})
		}
	}
	return sections
}

// AnalysisVM es el dato de la página.
type AnalysisVM struct {
	Page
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
	Tests             *ProjectTestsVM // pruebas inestables y lentas (resultados_pruebas.go)
	Coverage          []analysis.File // los que más líneas dejan sin cubrir
}

// FileHref lleva al archivo (y la línea) tal como estaba en el @N del informe.
func analysisFileHref(base string, tx uint64, path string, line int) string {
	href := base + "/archivo/" + refSeg("", tx) + "/" + escPath(path)
	if line > 0 {
		href += "#L" + strconv.Itoa(line)
	}
	return href
}

func analysisTx(base string, tx uint64) string { return base + "/cambio/" + strconv.FormatUint(tx, 10) }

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

func analysisBadge(f analysis.Finding) (kind, label string) {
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

func analysisPercent(covered, total int64) string {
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
func analysisIssueHref(public, base string, f analysis.Finding) string {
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
	body := "Resultado de un análisis en " + txRef(f.Tx) + ".\n\n" + fence + "text\n" + string(message) + "\n" + fence + "\n"
	if f.Path != "" {
		link := public + analysisFileHref(base, f.Tx, f.Path, f.Line)
		if u, err := url.Parse(public); err != nil || !dottedHost.MatchString(u.Host) {
			link = "<" + link + ">"
		}
		body += "\n" + link + "\n"
	}
	return base + "/issues/nuevo?" + url.Values{"titulo": {string(title)}, "cuerpo": {body}}.Encode()
}

// analysisMay dice si esta persona ve los resultados.
func (s *Server) analysisMay(ctx context.Context, u *store.User, ref ProjectRef) bool {
	return s.analysis != nil && u != nil && s.can(ctx, u, authz.ProjectLand, ref)
}

func (s *Server) analysisPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "private, no-store")
	if !s.analysisMay(ctx, u, ref) {
		s.fail(w, r, http.StatusForbidden, "No puedes ver los resultados de análisis", "Los ven quienes pueden entrar cambios en este proyecto.")
		return
	}
	pg, err := s.dbPage(ctx, ref, u, "analisis", "Análisis", Crumb{Label: "Análisis"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	vm, err := s.analysisVM(ctx, ref, r.URL.Query().Get("archivo"), analysisPick(r.URL.Query()))
	if err != nil {
		slog.ErrorContext(ctx, "análisis: no se pudo leer", "proyecto", ref.Project.Slug, "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los resultados", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
		return
	}
	vm.Page, vm.CanTriage = pg, s.can(ctx, u, authz.ProjectSettings, ref)
	if vm.File == "" {
		if vm.Tests, err = s.projectTests(ctx, ref.Project); err != nil {
			slog.ErrorContext(ctx, "análisis: no se pudieron leer las pruebas", "proyecto", ref.Project.Slug, "error", err)
		}
	}
	vm.PublicURL = strings.TrimRight(s.cfg.BaseURL, "/")
	if vm.Following, err = s.analysis.Following(ctx, ref.Project.ID, u.ID); err != nil {
		slog.ErrorContext(ctx, "análisis: no se pudo leer si pidió avisos", "proyecto", ref.Project.Slug, "error", err)
	}
	s.render(w, r, http.StatusOK, analysisPageView(vm))
}

// AnalysisPick es con qué se acotan las listas de resultados de la página; vacío, todos.
type AnalysisPick struct {
	Tool, Severity, Level string
	Security              bool
}

// Any dice si se está acotando.
func (p AnalysisPick) Any() bool { return p != AnalysisPick{} }

// analysisPick lee el filtro de la dirección; lo que no es un valor conocido no acota.
func analysisPick(q url.Values) AnalysisPick {
	p := AnalysisPick{Tool: q.Get("herramienta"), Security: q.Get("seguridad") == "1"}
	if v := q.Get("gravedad"); slices.Contains([]string{"critical", "high", "medium", "low"}, v) {
		p.Severity = v
	}
	if v := q.Get("nivel"); slices.Contains([]string{"error", "warning", "note", "none"}, v) {
		p.Level = v
	}
	return p
}

func (s *Server) analysisVM(ctx context.Context, ref ProjectRef, file string, pick AnalysisPick) (AnalysisVM, error) {
	vm := AnalysisVM{File: file, Pick: pick}
	id := ref.Project.ID
	all, err := s.analysis.Reports(ctx, id)
	if err != nil {
		return vm, err
	}
	for _, x := range all {
		if x.Current {
			vm.Reports = append(vm.Reports, x)
		}
	}
	var paths []string
	if file != "" {
		paths = []string{file}
	} else {
		vm.Trends = analysis.Trends(all, analysisTrendShown)
	}
	for _, x := range vm.Reports {
		if x.Kind == analysis.KindSARIF && !slices.Contains(vm.Tools, x.Tool) {
			vm.Tools = append(vm.Tools, x.Tool)
		}
	}
	slices.Sort(vm.Tools)
	sarif := analysis.IDs(all, analysis.KindSARIF, func(r analysis.Report) bool {
		return analysis.IsCurrent(r) && (pick.Tool == "" || r.Tool == pick.Tool)
	})
	if vm.NOpen, vm.NDismissed, err = s.analysis.Count(ctx, id, sarif, paths); err != nil {
		return vm, err
	}
	want := analysis.Filter{Reports: sarif, State: analysis.Open, Paths: paths, Limit: analysisShown, Severity: pick.Severity, Level: pick.Level, Security: pick.Security}
	if vm.Open, err = s.analysis.Findings(ctx, id, want); err != nil {
		return vm, err
	}
	if vm.New, err = s.analysis.NewSinceLast(ctx, id, vm.Open); err != nil {
		return vm, err
	}
	want.State = analysis.Dismissed
	if vm.Dismissed, err = s.analysis.Findings(ctx, id, want); err != nil {
		return vm, err
	}
	if pick.Any() { // acotando se cuenta lo que se enseña
		vm.NOpen, vm.NDismissed = len(vm.Open), len(vm.Dismissed)
	}
	vm.Coverage, err = s.analysis.Files(ctx, id, analysis.IDs(all, analysis.KindCoverage, analysis.IsCurrent), paths, true, analysisWorst, 0)
	return vm, err
}

// analysisFollow apunta o quita a quien mira de los avisos de cobertura que baja y errores nuevos.
func (s *Server) analysisFollow(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	on, done := r.PostFormValue("avisar") == "1", "Ya no te avisaremos de la cobertura ni de los errores nuevos."
	if on {
		done = "Te avisaremos cuando baje la cobertura o aparezcan errores nuevos."
	}
	if err := s.analysis.Follow(r.Context(), ref.Project.ID, u.ID, on); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No se guardó", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	s.finish(w, r, ref.Base()+"/analisis", nil, done)
}

func (s *Server) analysisDismiss(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	s.analysisTriage(w, r, ref, "analisis-descarte", func(ctx context.Context, id uuid.UUID) error {
		return s.analysis.Dismiss(ctx, ref.Project, id, actorOf(&u), r.FormValue("categoria"), r.FormValue("motivo"), clientIP(r))
	})
}

func (s *Server) analysisReopen(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	s.analysisTriage(w, r, ref, "analisis-reabierto", func(ctx context.Context, id uuid.UUID) error {
		return s.analysis.Reopen(ctx, ref.Project, id, actorOf(&u), clientIP(r))
	})
}

func (s *Server) analysisTriage(w http.ResponseWriter, r *http.Request, ref ProjectRef, done string, do func(context.Context, uuid.UUID) error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	code := done
	switch err := do(r.Context(), id); {
	case err == nil:
	case errors.Is(err, analysis.ErrReason):
		code = "analisis-motivo"
	case errors.Is(err, analysis.ErrState), errors.Is(err, analysis.ErrNotFound):
		code = "analisis-estado"
	case errors.Is(err, analysis.ErrLimit):
		code = "analisis-tope"
	default:
		slog.ErrorContext(r.Context(), "análisis: no se pudo cambiar el resultado", "proyecto", ref.Project.Slug, "error", err)
		code = "no-guardado"
	}
	s.setFlash(w, code)
	http.Redirect(w, r, ref.Base()+"/analisis", http.StatusSeeOther)
}

// ---- marcas en un archivo ----

type lineMark struct {
	findings      []string // mensajes, los primeros
	count         int
	covered, miss bool
}

// FileAnalysis es lo que un archivo enseña de los informes que valen para la versión que se mira.
type FileAnalysis struct {
	Findings  []analysis.Finding
	Total     int // abiertos en el archivo
	Covered   int // líneas cubiertas
	Coverable int
	Stale     []uint64 // @N de informes hechos sobre otro contenido del archivo
	marks     map[int]*lineMark
}

func (a *FileAnalysis) mark(n int) *lineMark {
	m := a.marks[n]
	if m == nil {
		m = &lineMark{}
		a.marks[n] = m
	}
	return m
}

// Class son las clases de la línea n (desde 1).
func (a *FileAnalysis) Class(n int) string {
	if a == nil || a.marks[n] == nil {
		return ""
	}
	m := a.marks[n]
	var classes []string
	if m.count > 0 {
		classes = append(classes, "an-res")
	}
	switch {
	case m.covered:
		classes = append(classes, "an-cubierta")
	case m.miss:
		classes = append(classes, "an-sin-cubrir")
	}
	return strings.Join(classes, " ")
}

// Label es lo que se dice de la línea n además de su número; vacío si nada. Las marcas no dependen solo del color.
func (a *FileAnalysis) Label(n int) string {
	if a == nil || a.marks[n] == nil {
		return ""
	}
	m := a.marks[n]
	var parts []string
	switch {
	case m.covered:
		parts = append(parts, "cubierta")
	case m.miss:
		parts = append(parts, "sin cubrir")
	}
	if m.count > 0 {
		parts = append(parts, plural(m.count, "resultado", "resultados")+": "+strings.Join(m.findings, " · "))
	}
	return strings.Join(parts, ", ")
}

// analysisReportsFor elige, por herramienta y categoría, el informe de ese @N si lo hay y si no el vigente.
func analysisReportsFor(all []analysis.Report, tx uint64) []analysis.Report {
	pick := map[[3]string]analysis.Report{}
	for _, x := range all {
		key := [3]string{x.Kind, x.Tool, x.Category}
		if x.Tx == tx || x.Current && pick[key].Tx != tx {
			pick[key] = x
		}
	}
	var out []analysis.Report
	for _, x := range all {
		if pick[[3]string{x.Kind, x.Tool, x.Category}].ID == x.ID {
			out = append(out, x)
		}
	}
	return out
}

// fileAnalysis arma las marcas de rel en tx. Un informe de otro @N vale entero si el archivo es idéntico allí; si cambió, solo
// sus resultados sobre líneas que siguen (analisis_seguir.go).
func (s *Server) fileAnalysis(ctx context.Context, ref ProjectRef, u *store.User, tx uint64, rel, hash string, lines int) *FileAnalysis {
	if ref.Trunk != "" || !s.analysisMay(ctx, u, ref) {
		return nil
	}
	out, err := s.loadFileAnalysis(ctx, ref.Project, tx, rel, hash, lines)
	if err != nil {
		slog.ErrorContext(ctx, "análisis: no se pudo marcar el archivo", "proyecto", ref.Project.Slug, "error", err)
		return nil
	}
	return out
}

func (s *Server) loadFileAnalysis(ctx context.Context, p store.Project, tx uint64, rel, hash string, lines int) (*FileAnalysis, error) {
	all, err := s.analysis.Reports(ctx, p.ID)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	same := map[uint64]bool{tx: true}
	out := &FileAnalysis{marks: map[int]*lineMark{}}
	kept := map[uint64][]int32{}
	move := func(f analysis.Finding) (analysis.Finding, bool) {
		at, seen := kept[f.Tx]
		if !seen && len(kept) < analysisProposalTxs {
			before, was := s.textAt(ctx, p, f.Tx, rel)
			now, is := s.textAt(ctx, p, tx, rel)
			if was && is {
				at, _ = udiff.KeptLines(ctx, before, now)
			}
			kept[f.Tx] = at
		}
		moved, ok := followFinding(f, at, txRef(f.Tx))
		moved.Tx = tx // el enlace de la línea movida es a lo que se está mirando
		return moved, ok
	}
	return s.markFileAnalysis(ctx, p, analysisReportsFor(all, tx), rel, lines, out, move, func(at uint64) bool {
		ok, seen := same[at]
		if !seen {
			info, err := s.catMemo(ctx, p, at, rel)
			ok = err == nil && info.Hash == hash && hash != ""
			same[at] = ok
			if !ok {
				out.Stale = append(out.Stale, at)
			}
		}
		return ok
	})
}

// markFileAnalysis pone en out lo que los informes picked dicen de rel, de los que valid acepta; nil si no queda nada. De los
// demás, move dice qué resultados se pueden seguir hasta lo que se mira.
func (s *Server) markFileAnalysis(ctx context.Context, p store.Project, picked []analysis.Report, rel string, lines int, out *FileAnalysis,
	move func(analysis.Finding) (analysis.Finding, bool), valid func(uint64) bool) (*FileAnalysis, error) {
	every := func(analysis.Report) bool { return true }
	paths := []string{rel}
	findings, err := s.analysis.Findings(ctx, p.ID, analysis.Filter{Reports: analysis.IDs(picked, analysis.KindSARIF, every), Paths: paths, Limit: analysisFileShown})
	if err != nil {
		return nil, err
	}
	files, err := s.analysis.Files(ctx, p.ID, analysis.IDs(picked, analysis.KindCoverage, every), paths, false, analysisFileShown, 0)
	if err != nil {
		return nil, err
	}
	for _, f := range findings {
		if !valid(f.Tx) {
			var ok bool
			if f, ok = move(f); !ok {
				continue
			}
		}
		out.Findings = append(out.Findings, f)
		for n := f.Line; n > 0 && n <= f.EndLine && n <= lines && n < f.Line+analysisMarkSpan; n++ {
			m := out.mark(n)
			if m.count++; len(m.findings) < 3 {
				m.findings = append(m.findings, f.Message)
			}
		}
	}
	out.Total = len(out.Findings)
	for _, c := range files {
		if !valid(c.Tx) {
			continue
		}
		for i := 0; i+1 < len(c.Hit); i += 2 {
			for n := int(c.Hit[i]); n <= int(c.Hit[i+1]) && n <= lines; n++ {
				out.mark(n).covered = true
			}
		}
		for i := 0; i+1 < len(c.Miss); i += 2 {
			for n := int(c.Miss[i]); n <= int(c.Miss[i+1]) && n <= lines; n++ {
				out.mark(n).miss = true
			}
		}
	}
	for _, m := range out.marks { // con varios informes, cubierta en uno es cubierta
		if m.covered {
			out.Covered++
			out.Coverable++
		} else if m.miss {
			out.Coverable++
		}
	}
	if len(out.Findings) == 0 && out.Coverable == 0 && len(out.Stale) == 0 {
		return nil, nil
	}
	return out, nil
}

// ---- panel de un cambio ----

// ChangeAnalysis es lo que un cambio enseña de los informes enviados sobre su @N.
type ChangeAnalysis struct {
	Reports  []analysis.Report
	Findings []analysis.Finding // primero los de archivos que el cambio tocó
	Touched  map[string]bool
	Open     int
}

// changeAnalysis lee los informes de tx; nil si no hay o quien mira no puede verlos.
func (s *Server) changeAnalysis(ctx context.Context, ref ProjectRef, u *store.User, tx uint64, changed []string) *ChangeAnalysis {
	if ref.Trunk != "" || !s.analysisMay(ctx, u, ref) {
		return nil
	}
	out, err := s.loadChangeAnalysis(ctx, ref.Project.ID, tx, changed)
	if err != nil {
		slog.ErrorContext(ctx, "análisis: no se pudo leer el del cambio", "proyecto", ref.Project.Slug, "error", err)
		return nil
	}
	return out
}

func (s *Server) loadChangeAnalysis(ctx context.Context, project uuid.UUID, tx uint64, changed []string) (*ChangeAnalysis, error) {
	all, err := s.analysis.Reports(ctx, project)
	if err != nil {
		return nil, err
	}
	at := func(x analysis.Report) bool { return x.Tx == tx }
	out := &ChangeAnalysis{Touched: map[string]bool{}}
	for _, x := range all {
		if at(x) {
			out.Reports = append(out.Reports, x)
		}
	}
	if len(out.Reports) == 0 {
		return nil, nil
	}
	ids := analysis.IDs(all, analysis.KindSARIF, at)
	if out.Open, _, err = s.analysis.Count(ctx, project, ids, nil); err != nil {
		return nil, err
	}
	for _, path := range changed {
		out.Touched[path] = true
	}
	if len(changed) > 0 {
		if out.Findings, err = s.analysis.Findings(ctx, project, analysis.Filter{Reports: ids, Paths: changed, Limit: analysisPanelShown}); err != nil {
			return nil, err
		}
	}
	if len(out.Findings) < analysisPanelShown {
		rest, err := s.analysis.Findings(ctx, project, analysis.Filter{Reports: ids, Limit: analysisPanelShown})
		if err != nil {
			return nil, err
		}
		for _, f := range rest {
			if len(out.Findings) < analysisPanelShown && !out.Touched[f.Path] {
				out.Findings = append(out.Findings, f)
			}
		}
	}
	return out, nil
}
