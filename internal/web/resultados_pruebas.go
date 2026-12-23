package web

// Los resultados de pruebas (internal/testresults) en la página de un cambio y en la de una propuesta. Los ven quienes ven el
// análisis (analysisMay): la salida de un fallo puede llevar lo que las pruebas impriman. Todo lo del informe se pinta como texto.

import (
	"context"
	"log/slog"
	"slices"
	"strconv"

	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/testresults"
	"jighub/internal/trunks"
	"jighub/internal/web/vistas/vbase"
)

// testsShown son las pruebas que no pasaron que salen en una página.
const testsShown = 20

func (s *Server) testResults() *testresults.Service {
	return &testresults.Service{Q: s.analysis.Q, Pool: s.analysis.Pool}
}

// loadTests lee lo de un destino; nil sin resultados. href dice a dónde lleva cada prueba.
func (s *Server) loadTests(ctx context.Context, p store.Project, to testresults.Target, href func(path string, line int) string) (*vbase.TestsVM, error) {
	t := s.testResults()
	counts, err := t.Count(ctx, p.ID, to)
	if err != nil || counts.Tests == 0 {
		return nil, err
	}
	reports, err := t.Reports(ctx, p.ID, to)
	if err != nil {
		return nil, err
	}
	out := &vbase.TestsVM{Counts: counts}
	for _, r := range reports {
		out.Omitted = max(out.Omitted, r.Omitted)
	}
	if counts.Failed+counts.Flaky == 0 {
		return out, nil
	}
	list, err := t.Results(ctx, p.ID, to, testresults.Filter{Bad: true, Limit: testsShown})
	if err != nil {
		return nil, err
	}
	keys := make([]string, len(list))
	for i, x := range list {
		keys[i] = x.Key
	}
	unstable, err := t.Flaky(ctx, p.ID, 100, keys...)
	if err != nil {
		return nil, err
	}
	for _, x := range list {
		row := vbase.TestRowV{Result: x, Unstable: x.Status == 2 || slices.ContainsFunc(unstable, func(f testresults.Flaky) bool {
			return f.Key == x.Key && f.Category == x.Category
		})}
		if x.Path != "" {
			row.Href = href(x.Path, x.Line)
		}
		out.Rows = append(out.Rows, row)
	}
	out.More = max(counts.Failed+counts.Flaky-len(out.Rows), 0)
	return out, nil
}

// changeTestResults son las pruebas de un @N; nil si no hay o quien mira no puede verlas.
func (s *Server) changeTestResults(ctx context.Context, ref vbase.ProjectRef, u *store.User, tx uint64) *vbase.TestsVM {
	if ref.Trunk != "" || !s.analysisMay(ctx, u, ref) {
		return nil
	}
	out, err := s.loadTests(ctx, ref.Project, testresults.Target{Tx: tx}, func(path string, line int) string {
		return vbase.AnalysisFileHref(ref.Base(), tx, path, line)
	})
	if err != nil {
		slog.ErrorContext(ctx, "pruebas: no se pudieron leer las del cambio", "proyecto", ref.Project.Slug, "error", err)
	}
	return out
}

// proposalTests son las de la versión actual de la propuesta. Un archivo que la versión toca se mira en «Archivos»; los demás
// son los de la base.
func (s *Server) proposalTests(ctx context.Context, ref vbase.ProjectRef, u *store.User, pr proposals.Proposal) *vbase.TestsVM {
	if ref.Trunk != "" || !s.analysisMay(ctx, u, ref) {
		return nil
	}
	var files []proposals.Change
	var read bool
	out, err := s.loadTests(ctx, ref.Project, testresults.Target{Proposal: pr.ID, Rev: pr.Rev}, func(path string, line int) string {
		if !read {
			read = true
			var err error
			if files, err = s.props.Files(ctx, pr, pr.Rev); err != nil {
				slog.ErrorContext(ctx, "pruebas: no se pudieron leer los archivos de la propuesta", "proyecto", ref.Project.Slug, "error", err)
			}
		}
		if slices.ContainsFunc(files, func(f proposals.Change) bool { return f.Path == path }) || pr.Trunk != trunks.Principal {
			return ref.Base() + "/propuestas/" + strconv.Itoa(pr.Number) + "/archivos"
		}
		return vbase.AnalysisFileHref(ref.Base(), pr.BaseTx, path, line)
	})
	if err != nil {
		slog.ErrorContext(ctx, "pruebas: no se pudieron leer las de la propuesta", "proyecto", ref.Project.Slug, "error", err)
	}
	return out
}

// projectTestsShown son las inestables y las más lentas que salen en «Análisis».
const projectTestsShown = 20

// projectTests lee las inestables y las más lentas; nil sin ningún resultado que enseñar. Quien llama comprobó el permiso.
func (s *Server) projectTests(ctx context.Context, p store.Project) (*vbase.ProjectTestsVM, error) {
	t := s.testResults()
	out := &vbase.ProjectTestsVM{}
	var err error
	if out.Unstable, err = t.Flaky(ctx, p.ID, projectTestsShown); err != nil {
		return nil, err
	}
	if out.Tx, err = t.LatestTx(ctx, p.ID); err != nil {
		return nil, err
	}
	if out.Tx > 0 {
		if out.Slow, err = t.Results(ctx, p.ID, testresults.Target{Tx: out.Tx}, testresults.Filter{Slowest: true, Limit: projectTestsShown}); err != nil {
			return nil, err
		}
	}
	if out.Tx == 0 && len(out.Unstable) == 0 {
		return nil, nil
	}
	return out, nil
}
