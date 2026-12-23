package proposals

// Los umbrales de análisis de una propuesta (internal/analysis/umbrales.go): como «conversaciones resueltas», el que bloquea
// se mira al unir, al aprobar lo que retuvo una zona y en la lista de lo que falta. Solo pesa sobre unir propuestas: lo que
// entra directo al tronco no pasa por aquí.

import (
	"context"
	"strconv"

	"jighub/internal/analysis"
	"jighub/internal/store"
)

func (s *Service) analysisResults(ctx context.Context, p store.Project, pr Proposal) ([]analysis.ThresholdResult, error) {
	return (&analysis.Service{Q: s.q}).CheckProposal(ctx, p.ID, pr.ID, pr.Rev)
}

// analysisHeld es por qué un umbral que bloquea no deja unir pr; "" si nada lo impide.
func (s *Service) analysisHeld(ctx context.Context, p store.Project, pr Proposal) (string, error) {
	results, err := s.analysisResults(ctx, p, pr)
	if err != nil {
		return "", err
	}
	return analysis.Holds(results), nil
}

// analysisGuard es analysisHeld como negativa a quien une.
func (s *Service) analysisGuard(ctx context.Context, p store.Project, pr Proposal) error {
	why, err := s.analysisHeld(ctx, p, pr)
	if err != nil || why == "" {
		return err // ante la duda, no se une
	}
	return fail("%s Este proyecto no deja unir sin cumplirlo. No se unió.", why)
}

// needAnalysis pone un punto por umbral. El detalle solo lo ve quien puede unir, que es quien ve los resultados: a los demás
// se les dice, si alguno bloquea, que hay uno, sin nombre ni estado.
func (s *Service) needAnalysis(ctx context.Context, p store.Project, pr Proposal, who Asker, add func(MergeNeed)) error {
	results, err := s.analysisResults(ctx, p, pr)
	if err != nil {
		return err
	}
	for i, r := range results {
		if !who.CanLand {
			if r.Blocks {
				add(MergeNeed{Key: "analysis", State: NeedMissing, Optional: true, Title: "Hay comprobaciones de análisis que solo ve quien puede entrar cambios",
					Who: whoLander})
				return nil
			}
			continue
		}
		n := MergeNeed{Key: "analysis-" + strconv.Itoa(i+1), State: NeedDone, Title: r.Name(), Detail: r.Detail}
		if r.State != analysis.ThresholdPass {
			n.State, n.Optional, n.Who = NeedMissing, !r.Blocks, "@"+pr.Author.Handle
			if r.State == analysis.ThresholdFail {
				n.Action = "Arréglalo y sube una versión nueva con sus informes."
				if r.Blocks {
					n.State = NeedBlocked
				}
			} else {
				n.Action = "Envía el informe de esta versión (jh analisis, API o MCP)."
			}
		}
		add(n)
	}
	return nil
}
