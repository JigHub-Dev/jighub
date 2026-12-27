package web

// Las marcas de análisis en «Archivos» de una propuesta. Valen los informes enviados sobre la versión que se mira
// (analysis/proposal.go) y, de los de un @N, los hechos sobre un archivo que es, byte a byte, el que la versión deja (misma
// huella). De una herramienta con informe de la versión no se miran los del @N. Si la versión no tiene informes, valen los
// resultados de la anterior que los tenga. De lo dicho sobre otro contenido solo valen los resultados cuyas líneas siguen
// (analisis_seguir.go), y cada uno dice de dónde viene; la cobertura no se traslada.
// Las ven quienes pueden ver la propuesta y, además, los resultados de análisis (analysisMay).

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"jighub/internal/analysis"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/udiff"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// analysisProposalTxs son los @N distintos que se leen de jig como mucho para buscar el contenido de un archivo.
const analysisProposalTxs = 20

// contentHashAt es la huella (proposals.ContentHash) de rel en tx.
func (s *Server) contentHashAt(ctx context.Context, p store.Project, tx uint64, rel string) (string, error) {
	return memo(s.cache, fmt.Sprintf("thash:%s:%d:%s", s.ambito(ctx, p), tx, rel), forever, func() (string, error) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		b, _, err := s.jd.ReadFile(cctx, p.JigdProject, tx, rel, proposals.MaxFileBytes)
		if err != nil {
			return "", err
		}
		return proposals.ContentHash(b), nil
	})
}

// analysisReportsSame elige, por herramienta y categoría, el informe más reciente hecho sobre un @N donde same dice que sí.
// all viene de lo más nuevo a lo más viejo.
func analysisReportsSame(all []analysis.Report, same func(tx uint64) bool) []analysis.Report {
	picked := map[[3]string]bool{}
	var out []analysis.Report
	for _, x := range all {
		key := [3]string{x.Kind, x.Tool, x.Category}
		if !picked[key] && same(x.Tx) {
			picked[key] = true
			out = append(out, x)
		}
	}
	return out
}

// analysisProposalHref es la dirección de las marcas de la versión actual de la propuesta; vacía si no se pueden ver o no hay
// informes.
func (s *Server) analysisProposalHref(ctx context.Context, ref vbase.ProjectRef, u *store.User, pr proposals.Proposal) string {
	base := ref.Base() + "/propuestas/" + strconv.Itoa(pr.Number)
	href := base + "/analisis/" + strconv.Itoa(pr.Rev)
	if s.analysisDiffHref(ctx, ref, u, base) != "" {
		return href
	}
	if ref.Trunk != "" || !s.analysisMay(ctx, u, ref) {
		return ""
	}
	mine, err := s.analysis.ProposalReports(ctx, ref.Project.ID, pr.ID, pr.Rev)
	if err != nil {
		slog.ErrorContext(ctx, "análisis: no se pudo mirar los de la propuesta", "proyecto", ref.Project.Slug, "error", err)
	}
	if len(mine) == 0 {
		earlier, err := s.analysis.ProposalEarlierRev(ctx, ref.Project.ID, pr.ID, pr.Rev)
		if err != nil {
			slog.ErrorContext(ctx, "análisis: no se pudo mirar los de versiones anteriores", "proyecto", ref.Project.Slug, "error", err)
		}
		if earlier == 0 {
			return ""
		}
	}
	return href
}

// analysisDigest es el resumen de los informes de la versión actual, para quien ve el análisis.
func (s *Server) analysisDigest(ctx context.Context, ref vbase.ProjectRef, u *store.User, pr proposals.Proposal) *analysis.ProposalDigest {
	if ref.Trunk != "" || !s.analysisMay(ctx, u, ref) {
		return nil
	}
	out, err := s.analysis.Digest(ctx, ref.Project.ID, pr.ID, pr.Rev)
	if err != nil {
		slog.ErrorContext(ctx, "análisis: no se pudo resumir el de la propuesta", "proyecto", ref.Project.Slug, "error", err)
	}
	return out
}

// markProposalAnalysis añade a a lo que los informes de la versión dicen de rel.
func markProposalAnalysis(a *vbase.FileAnalysis, reports []analysis.ProposalReport, rel string, lines int) {
	for _, r := range reports {
		for _, f := range r.Findings {
			if f.Path != rel {
				continue
			}
			found := analysis.Finding{Tool: r.Tool, Category: r.Category, RuleID: f.RuleID, RuleName: f.RuleName, Help: f.Help,
				HelpURL: f.HelpURL, Level: f.Level, Severity: f.Severity, Security: f.Security, Path: f.Path, Line: int(f.Line),
				EndLine: int(f.EndLine), Message: f.Message}
			a.Findings = append(a.Findings, found)
			for n := found.Line; n > 0 && n <= found.EndLine && n <= lines && n < found.Line+vcodigo.AnalysisMarkSpan; n++ {
				m := a.Mark(n)
				if m.Count++; len(m.Findings) < 3 {
					m.Findings = append(m.Findings, found.Message)
				}
			}
		}
		for _, c := range r.Files {
			if c.Path != rel {
				continue
			}
			for i := 0; i+1 < len(c.Hit); i += 2 {
				for n := int(c.Hit[i]); n <= int(c.Hit[i+1]) && n <= lines; n++ {
					a.Mark(n).Covered = true
				}
			}
			for i := 0; i+1 < len(c.Miss); i += 2 {
				for n := int(c.Miss[i]); n <= int(c.Miss[i+1]) && n <= lines; n++ {
					a.Mark(n).Miss = true
				}
			}
		}
	}
}

// earlierFindings son los resultados de la versión anterior con informes sobre rel: todos si rel sigue igual (huella hash) y,
// si cambió, los de las líneas que siguen; cada uno dice de qué versión es. La cobertura no se arrastra: con otras pruebas puede
// ser otra sin que el archivo cambie.
func (s *Server) earlierFindings(ctx context.Context, p store.Project, pr proposals.Proposal, rel, hash string) ([]analysis.ProposalReport, error) {
	project := p.ID
	rev, err := s.analysis.ProposalEarlierRev(ctx, project, pr.ID, pr.Rev)
	if err != nil || rev == 0 {
		return nil, err
	}
	files, err := s.props.Files(ctx, pr, rev)
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(files, func(f proposals.Change) bool { return f.Path == rel && f.Op != "delete" })
	if at < 0 {
		return nil, nil
	}
	reports, err := s.analysis.ProposalReports(ctx, project, pr.ID, rev)
	if err != nil {
		return nil, err
	}
	if files[at].NewHash != hash {
		before, was := s.versionText(ctx, p, pr, rev, rel)
		now, is := s.versionText(ctx, p, pr, pr.Rev, rel)
		var kept []int32
		if was && is {
			kept, _ = udiff.KeptLines(ctx, before, now)
		}
		followProposal(reports, kept, rel)
	}
	for i := range reports {
		reports[i].Files = nil
		for j := range reports[i].Findings {
			reports[i].Findings[j].Message = textos.RevisionAgentesMarcasDeLaVersion.T(ctx, rev, reports[i].Findings[j].Message)
		}
	}
	return slices.DeleteFunc(reports, func(r analysis.ProposalReport) bool { return r.Kind != analysis.KindSARIF }), nil
}

// propAnalysisJSON son las líneas marcadas de un archivo tal como lo deja la versión {v}. Si la actual ya es otra, ninguna:
// lo pintado no es eso.
func (s *Server) propAnalysisJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if ref.Trunk != "" || !s.analysisMay(r.Context(), u, ref) {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.RevisionAgentesMarcasNoVisibles.T(r.Context())})
		return
	}
	rel, err := cleanPath(r.URL.Query().Get("archivo"))
	if err != nil || rel == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.RevisionAgentesMarcasRutaInvalida.T(r.Context())})
		return
	}
	none := analysisDiffMarks(r.Context(), nil)
	if r.PathValue("v") != strconv.Itoa(pr.Rev) {
		s.writeJSON(w, http.StatusOK, none)
		return
	}
	ctx, release, err := s.props.ReserveView(r.Context(), pr)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	// Sin sesión para File a propósito: lo borrado (Purged) no se rearma, y sobre lo rearmado no se marca nada.
	c, found, err := s.props.File(ctx, ref.Project, pr, rel, false)
	var all []analysis.Report
	var mine []analysis.ProposalReport
	if err == nil && found && !c.Binary && !c.Purged && c.NewHash != "" && c.Op != "delete" {
		if mine, err = s.analysis.ProposalReports(ctx, ref.Project.ID, pr.ID, pr.Rev); err == nil {
			all, err = s.analysis.Reports(ctx, ref.Project.ID)
		}
		if err == nil && len(mine) == 0 {
			mine, err = s.earlierFindings(ctx, ref.Project, pr, rel, c.NewHash)
		}
		all = slices.DeleteFunc(all, func(x analysis.Report) bool {
			return slices.ContainsFunc(mine, func(m analysis.ProposalReport) bool {
				return m.Kind == x.Kind && m.Tool == x.Tool && m.Category == x.Category
			})
		})
	}
	var a *vbase.FileAnalysis
	if err == nil && len(all) > 0 {
		seen := map[uint64]bool{}
		picked := analysisReportsSame(all, func(tx uint64) bool {
			same, ok := seen[tx]
			if !ok && tx > 0 && len(seen) < analysisProposalTxs {
				hash, err := s.contentHashAt(ctx, ref.Project, tx, rel)
				same = err == nil && hash == c.NewHash // en ese @N no está o no se pudo leer: no vale
				seen[tx] = same
			}
			return same
		})
		// De una herramienta sin informe sobre este contenido, el vigente: sus resultados se siguen línea a línea.
		have := map[[3]string]bool{}
		for _, x := range picked {
			have[[3]string{x.Kind, x.Tool, x.Category}] = true
		}
		for _, x := range all {
			if x.Kind == analysis.KindSARIF && x.Current && !have[[3]string{x.Kind, x.Tool, x.Category}] {
				picked = append(picked, x)
			}
		}
		now, read := "", false
		kept := map[uint64][]int32{}
		move := func(f analysis.Finding) (analysis.Finding, bool) {
			if !read {
				now, _ = s.versionText(ctx, ref.Project, pr, pr.Rev, rel)
				read = true
			}
			at, ok := kept[f.Tx]
			if !ok && now != "" && len(kept) < analysisProposalTxs {
				if before, was := s.textAt(ctx, ref.Project, f.Tx, rel); was {
					at, _ = udiff.KeptLines(ctx, before, now)
				}
				kept[f.Tx] = at
			}
			return followFinding(f, at, vbase.TxRef(f.Tx))
		}
		a, err = s.markFileAnalysis(ctx, ref.Project, picked, rel, analysisDiffLines, &vbase.FileAnalysis{Marks: map[int]*vbase.LineMark{}},
			move, func(tx uint64) bool { return seen[tx] })
	}
	if err == nil && len(mine) > 0 {
		if a == nil {
			a = &vbase.FileAnalysis{Marks: map[int]*vbase.LineMark{}}
		}
		markProposalAnalysis(a, mine, rel, analysisDiffLines)
	}
	if err != nil {
		slog.ErrorContext(ctx, "análisis: no se pudo marcar la propuesta", "proyecto", ref.Project.Slug, "error", err)
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": textos.RevisionAgentesMarcasNoLeimos.T(ctx)})
		return
	}
	s.writeJSON(w, http.StatusOK, analysisDiffMarks(ctx, a))
}
