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
	"strings"

	"github.com/google/uuid"

	"jighub/internal/analysis"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/udiff"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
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
	vbase.AuditText(audit.AnalysisDismissed, textos.CodigoAnalisisAuditDescarto)
	vbase.AuditText(audit.AnalysisReopened, textos.CodigoAnalisisAuditReabrio)
	vbase.AuditText(audit.AnalysisReportDeleted, textos.CodigoAnalisisAuditBorro)
	vbase.AuditText(audit.AnalysisReportRestored, textos.CodigoAnalisisAuditRestauro)
	flashTexts["analisis-descarte"] = [2]string{"ok", textos.CodigoAnalisisFlashDescarte.En(idioma.ES)}
	flashTexts["analisis-reabierto"] = [2]string{"ok", textos.CodigoAnalisisFlashReabierto.En(idioma.ES)}
	flashTexts["analisis-motivo"] = [2]string{"aviso", textos.CodigoAnalisisFlashMotivo.En(idioma.ES)}
	flashTexts["analisis-estado"] = [2]string{"aviso", textos.CodigoAnalisisFlashEstado.En(idioma.ES)}
	flashTexts["analisis-tope"] = [2]string{"aviso", textos.CodigoAnalisisFlashTope.En(idioma.ES)}
	flashTexts["analisis-borrado"] = [2]string{"ok", textos.CodigoAnalisisFlashBorrado.En(idioma.ES)}
}

// analysisFlashText pasa al idioma de ctx un aviso de esta pantalla, que flashTexts guarda en español.
func analysisFlashText(ctx context.Context, es string) string {
	for _, t := range []idioma.Texto{textos.CodigoAnalisisFlashDescarte, textos.CodigoAnalisisFlashReabierto, textos.CodigoAnalisisFlashMotivo,
		textos.CodigoAnalisisFlashEstado, textos.CodigoAnalisisFlashTope, textos.CodigoAnalisisFlashBorrado, textos.CodigoAnalisisFlashLote,
		textos.CodigoAnalisisFlashMarca} {
		if es == t.En(idioma.ES) {
			return t.T(ctx)
		}
	}
	return es
}

// analysisMay dice si esta persona ve los resultados.
func (s *Server) analysisMay(ctx context.Context, u *store.User, ref vbase.ProjectRef) bool {
	return s.analysis != nil && u != nil && s.can(ctx, u, authz.ProjectLand, ref)
}

func (s *Server) analysisPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "private, no-store")
	if !s.analysisMay(ctx, u, ref) {
		s.fail(w, r, http.StatusForbidden, textos.CodigoAnalisisNoPuedesVer.T(ctx), textos.CodigoAnalisisLosVen.T(ctx))
		return
	}
	pg, err := s.dbPage(ctx, ref, u, "analisis", textos.CodigoAnalisisAnalisis.T(ctx), vbase.Crumb{Label: textos.CodigoAnalisisAnalisis.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = analysisFlashText(ctx, text), kind
	}
	vm, err := s.analysisVM(ctx, ref, r.URL.Query().Get("archivo"), analysisPick(r.URL.Query()))
	if err != nil {
		slog.ErrorContext(ctx, "análisis: no se pudo leer", "proyecto", ref.Project.Slug, "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.CodigoAnalisisNoLeidos.T(ctx), textos.CodigoAnalisisFalloLectura.T(ctx))
		return
	}
	vm.Page, vm.CanTriage = pg, s.can(ctx, u, authz.ProjectSettings, ref)
	if vm.File == "" {
		if vm.Tests, err = s.projectTests(ctx, ref.Project); err != nil {
			slog.ErrorContext(ctx, "análisis: no se pudieron leer las pruebas", "proyecto", ref.Project.Slug, "error", err)
			vm.TestsUnread = true
		}
	}
	vm.PublicURL = strings.TrimRight(s.cfg.BaseURL, "/")
	if vm.Following, err = s.analysis.Following(ctx, ref.Project.ID, u.ID); err != nil {
		slog.ErrorContext(ctx, "análisis: no se pudo leer si pidió avisos", "proyecto", ref.Project.Slug, "error", err)
		vm.FollowingUnread = true
	}
	s.render(w, r, http.StatusOK, vcodigo.AnalysisPageView(vm))
}

// analysisPick lee el filtro de la dirección; lo que no es un valor conocido no acota.
func analysisPick(q url.Values) vcodigo.AnalysisPick {
	p := vcodigo.AnalysisPick{Tool: q.Get("herramienta"), Security: q.Get("seguridad") == "1"}
	if v := q.Get("gravedad"); slices.Contains([]string{"critical", "high", "medium", "low"}, v) {
		p.Severity = v
	}
	if v := q.Get("nivel"); slices.Contains([]string{"error", "warning", "note", "none"}, v) {
		p.Level = v
	}
	return p
}

func (s *Server) analysisVM(ctx context.Context, ref vbase.ProjectRef, file string, pick vcodigo.AnalysisPick) (vcodigo.AnalysisVM, error) {
	vm := vcodigo.AnalysisVM{File: file, Pick: pick}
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
		vm.Trends = analysis.Trends(all, vcodigo.AnalysisTrendShown)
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
	want := analysis.Filter{Reports: sarif, State: analysis.Open, Paths: paths, Limit: vcodigo.AnalysisShown, Severity: pick.Severity, Level: pick.Level, Security: pick.Security}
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
	vm.Coverage, err = s.analysis.Files(ctx, id, analysis.IDs(all, analysis.KindCoverage, analysis.IsCurrent), paths, true, vcodigo.AnalysisWorst, 0)
	return vm, err
}

// analysisFollow apunta o quita a quien mira de los avisos de cobertura que baja y errores nuevos.
func (s *Server) analysisFollow(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	on, done := r.PostFormValue("avisar") == "1", textos.CodigoAnalisisYaNoAvisaremos.T(r.Context())
	if on {
		done = textos.CodigoAnalisisTeAvisaremos.T(r.Context())
	}
	if err := s.analysis.Follow(r.Context(), ref.Project.ID, u.ID, on); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.CodigoAnalisisNoSeGuardo.T(r.Context()), textos.CodigoAnalisisFalloNuestro.T(r.Context()))
		return
	}
	s.finish(w, r, ref.Base()+"/analisis", nil, done)
}

func (s *Server) analysisDismiss(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	s.analysisTriage(w, r, ref, "analisis-descarte", func(ctx context.Context, id uuid.UUID) error {
		return s.analysis.Dismiss(ctx, ref.Project, id, actorOf(&u), r.FormValue("categoria"), r.FormValue("motivo"), clientIP(r))
	})
}

func (s *Server) analysisReopen(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	s.analysisTriage(w, r, ref, "analisis-reabierto", func(ctx context.Context, id uuid.UUID) error {
		return s.analysis.Reopen(ctx, ref.Project, id, actorOf(&u), clientIP(r))
	})
}

func (s *Server) analysisTriage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, done string, do func(context.Context, uuid.UUID) error) {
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
func (s *Server) fileAnalysis(ctx context.Context, ref vbase.ProjectRef, u *store.User, tx uint64, rel, hash string, lines int) *vbase.FileAnalysis {
	if ref.Trunk != "" || !s.analysisMay(ctx, u, ref) {
		return nil
	}
	out, err := s.loadFileAnalysis(ctx, ref.Project, tx, rel, hash, lines)
	if err != nil {
		slog.ErrorContext(ctx, "análisis: no se pudo marcar el archivo", "proyecto", ref.Project.Slug, "error", err)
		return &vbase.FileAnalysis{Unread: true} // sin marcas no es «sin resultados»
	}
	return out
}

func (s *Server) loadFileAnalysis(ctx context.Context, p store.Project, tx uint64, rel, hash string, lines int) (*vbase.FileAnalysis, error) {
	all, err := s.analysis.Reports(ctx, p.ID)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	same := map[uint64]bool{tx: true}
	out := &vbase.FileAnalysis{Marks: map[int]*vbase.LineMark{}}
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
		moved, ok := followFinding(f, at, vbase.TxRef(f.Tx))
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
func (s *Server) markFileAnalysis(ctx context.Context, p store.Project, picked []analysis.Report, rel string, lines int, out *vbase.FileAnalysis,
	move func(analysis.Finding) (analysis.Finding, bool), valid func(uint64) bool) (*vbase.FileAnalysis, error) {
	every := func(analysis.Report) bool { return true }
	paths := []string{rel}
	findings, err := s.analysis.Findings(ctx, p.ID, analysis.Filter{Reports: analysis.IDs(picked, analysis.KindSARIF, every), Paths: paths, Limit: vcodigo.AnalysisFileShown})
	if err != nil {
		return nil, err
	}
	files, err := s.analysis.Files(ctx, p.ID, analysis.IDs(picked, analysis.KindCoverage, every), paths, false, vcodigo.AnalysisFileShown, 0)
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
		for n := f.Line; n > 0 && n <= f.EndLine && n <= lines && n < f.Line+vcodigo.AnalysisMarkSpan; n++ {
			m := out.Mark(n)
			if m.Count++; len(m.Findings) < 3 {
				m.Findings = append(m.Findings, f.Message)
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
				out.Mark(n).Covered = true
			}
		}
		for i := 0; i+1 < len(c.Miss); i += 2 {
			for n := int(c.Miss[i]); n <= int(c.Miss[i+1]) && n <= lines; n++ {
				out.Mark(n).Miss = true
			}
		}
	}
	for _, m := range out.Marks { // con varios informes, cubierta en uno es cubierta
		if m.Covered {
			out.Covered++
			out.Coverable++
		} else if m.Miss {
			out.Coverable++
		}
	}
	if len(out.Findings) == 0 && out.Coverable == 0 && len(out.Stale) == 0 {
		return nil, nil
	}
	return out, nil
}

// ---- panel de un cambio ----

// changeAnalysis lee los informes de tx; nil si no hay o quien mira no puede verlos.
func (s *Server) changeAnalysis(ctx context.Context, ref vbase.ProjectRef, u *store.User, tx uint64, changed []string) *vbase.ChangeAnalysis {
	if ref.Trunk != "" || !s.analysisMay(ctx, u, ref) {
		return nil
	}
	out, err := s.loadChangeAnalysis(ctx, ref.Project.ID, tx, changed)
	if err != nil {
		slog.ErrorContext(ctx, "análisis: no se pudo leer el del cambio", "proyecto", ref.Project.Slug, "error", err)
		return &vbase.ChangeAnalysis{Unread: true}
	}
	if out != nil {
		if out.Changed, err = s.changedCoverage(ctx, ref.Project, out.Reports, tx, changed); err != nil {
			logChanged(ctx, ref.Project.Slug, err)
			out.ChangedUnread = true
		}
	}
	return out
}

func (s *Server) loadChangeAnalysis(ctx context.Context, project uuid.UUID, tx uint64, changed []string) (*vbase.ChangeAnalysis, error) {
	all, err := s.analysis.Reports(ctx, project)
	if err != nil {
		return nil, err
	}
	at := func(x analysis.Report) bool { return x.Tx == tx }
	out := &vbase.ChangeAnalysis{Touched: map[string]bool{}}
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
		if out.Findings, err = s.analysis.Findings(ctx, project, analysis.Filter{Reports: ids, Paths: changed, Limit: vcodigo.AnalysisPanelShown}); err != nil {
			return nil, err
		}
	}
	if len(out.Findings) < vcodigo.AnalysisPanelShown {
		rest, err := s.analysis.Findings(ctx, project, analysis.Filter{Reports: ids, Limit: vcodigo.AnalysisPanelShown})
		if err != nil {
			return nil, err
		}
		for _, f := range rest {
			if len(out.Findings) < vcodigo.AnalysisPanelShown && !out.Touched[f.Path] {
				out.Findings = append(out.Findings, f)
			}
		}
	}
	return out, nil
}
