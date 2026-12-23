package analysis

// El resumen de lo que dicen los informes de una versión de propuesta, para su página: cuántos resultados trae cada
// herramienta, cuáles no estaban en el tronco y cuánto de lo cambiado cubren las pruebas. Las mismas cuentas que los umbrales
// (umbrales.go), haya umbrales o no.

import (
	"cmp"
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// MaxDigestNew son los resultados nuevos que se nombran en el resumen.
const MaxDigestNew = 10

// ProposalDigest es el resumen de los informes de una versión.
type ProposalDigest struct {
	Tools []DigestTool
	New   []DigestFinding // los nuevos más graves, hasta MaxDigestNew
	NNew  int
	// Changed son las líneas cambiadas que algún informe de cobertura mide y Covered, las cubiertas. HasCoverage dice que hay
	// informe de cobertura y Measured, que se envió con las líneas cambiadas.
	Covered, Changed      int64
	HasCoverage, Measured bool
}

// DigestTool son los resultados de una herramienta. Cut: el informe no cupo entero.
type DigestTool struct {
	Tool, Category, By string
	Results, New       int
	Cut                bool
}

// DigestFinding es un resultado nuevo.
type DigestFinding struct {
	Tool string
	Result
}

// Digest arma el resumen de la versión rev; nil si no se envió nada sobre ella.
func (s *Service) Digest(ctx context.Context, project, proposal uuid.UUID, rev int) (*ProposalDigest, error) {
	reports, err := s.ProposalReports(ctx, project, proposal, rev)
	if err != nil || len(reports) == 0 {
		return nil, err
	}
	known, err := s.trunkPrints(ctx, project, reports)
	if err != nil {
		return nil, err
	}
	return digest(reports, known), nil
}

// NewInProposal dice si un resultado de la versión no está en el tronco, con la misma cuenta que el resumen y los umbrales.
func (s *Service) NewInProposal(ctx context.Context, project uuid.UUID, reports []ProposalReport) (func(r ProposalReport, f Result) bool, error) {
	known, err := s.trunkPrints(ctx, project, reports)
	if err != nil {
		return nil, err
	}
	return func(r ProposalReport, f Result) bool { return !known[[2]string{r.Tool, r.Category}][f.Fingerprint] }, nil
}

// trunkPrints son, por herramienta y categoría de reports, las huellas que ya tiene el tronco.
func (s *Service) trunkPrints(ctx context.Context, project uuid.UUID, reports []ProposalReport) (map[[2]string]map[string]bool, error) {
	known := map[[2]string]map[string]bool{}
	for _, r := range reports {
		if r.Kind != KindSARIF {
			continue
		}
		prints, err := s.Q.ListAnalysisBaselineFingerprints(ctx, store.ListAnalysisBaselineFingerprintsParams{ProjectID: project,
			Tool: r.Tool, Category: r.Category})
		if err != nil {
			return nil, err
		}
		set := make(map[string]bool, len(prints))
		for _, f := range prints {
			set[f] = true
		}
		known[[2]string{r.Tool, r.Category}] = set
	}
	return known, nil
}

// digest resume reports; known son, por herramienta y categoría, las huellas que ya tiene el tronco.
func digest(reports []ProposalReport, known map[[2]string]map[string]bool) *ProposalDigest {
	out := &ProposalDigest{Measured: true}
	var coverage []ProposalReport
	for _, r := range reports {
		if r.Kind == KindCoverage {
			coverage = append(coverage, r)
			continue
		}
		t := DigestTool{Tool: r.Tool, Category: r.Category, By: r.By, Results: r.Results, Cut: r.Results > len(r.Findings) && r.Results >= MaxProposalFindings}
		for _, f := range r.Findings {
			if !known[[2]string{r.Tool, r.Category}][f.Fingerprint] {
				t.New++
				out.New = append(out.New, DigestFinding{Tool: r.Tool, Result: f})
			}
		}
		out.NNew += t.New
		out.Tools = append(out.Tools, t)
	}
	slices.SortStableFunc(out.New, func(a, b DigestFinding) int { return cmp.Compare(a.Rank, b.Rank) })
	out.New = out.New[:min(len(out.New), MaxDigestNew)]
	if len(coverage) > 0 {
		out.HasCoverage = true
		out.Covered, out.Changed, out.Measured = changedCoverage(coverage)
	}
	return out
}
