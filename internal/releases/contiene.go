package releases

// En qué versiones publicadas está un @N de principal (web, API, MCP y `jh cambio donde`). Las de principal se deciden con sus
// reversiones; las de un tronco de versión, con trunks.Chain.At en su corte.

import (
	"context"

	"jighub/internal/store"
	"jighub/internal/trunks"
)

// Containing son la primera publicada que lleva el cambio y la primera que además no es preliminar.
type Containing struct {
	First, Stable *store.ReleasesContainingRow
	// TrunkErr: no se pudo saber de las cortadas en un tronco de versión, y no se cuentan.
	TrunkErr error
}

// Containing mira dónde salió el @N tx de principal. inPrincipal dice si principal@upTo lo tiene (upTo >= tx). chain es el
// seguimiento de injertos si quien llama ya lo tiene; nil: se arma solo cuando hay alguna versión de un tronco.
func (s *Service) Containing(ctx context.Context, p store.Project, tx uint64, chain *trunks.Chain, inPrincipal func(upTo uint64) bool) (Containing, error) {
	var out Containing
	rows, err := s.q.ReleasesContaining(ctx, store.ReleasesContainingParams{ProjectID: p.ID, Since: int64(tx)})
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		if r.Trunk == trunks.Principal {
			if !inPrincipal(uint64(r.Tx)) {
				continue
			}
		} else {
			if out.TrunkErr != nil {
				continue
			}
			if chain == nil {
				if chain, out.TrunkErr = s.chainNow(ctx, p); out.TrunkErr != nil {
					continue
				}
			}
			in, err := chain.At(ctx, r.Trunk, uint64(r.Tx), tx)
			if err != nil {
				out.TrunkErr = err
				continue
			}
			if !in.Has() {
				continue
			}
		}
		if out.First == nil {
			out.First = &r
		}
		if !r.Prerelease {
			out.Stable = &r
			break
		}
	}
	return out, nil
}

// chainNow es el seguimiento de injertos sobre los troncos que jig da ahora. extra son injertos que ya dijo una ficha.
func (s *Service) chainNow(ctx context.Context, p store.Project, extra ...trunks.Graft) (*trunks.Chain, error) {
	if s.trunks == nil {
		return nil, ErrNoTrunks
	}
	ts, err := s.trunks.Graph(ctx, p)
	if err != nil {
		return nil, err
	}
	trunks.AddGrafts(ts, extra)
	return s.trunks.Chain(p, ts), nil
}
