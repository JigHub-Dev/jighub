package web

// «Tu arreglo salió en una versión»: al publicar, quien abrió cada issue que corrigen los cambios que estrena la versión recibe
// un aviso. Sirve donde no hay entornos y a quien reportó sin ser del proyecto (despliegues_arreglos.go).

import (
	"context"
	"log/slog"

	"jighub/internal/releases"
	"jighub/internal/relwatch"
	"jighub/internal/store"
)

// fixReleasedNotice mira (versión anterior, esta] de principal. En la primera versión no se sabe qué es nuevo, y las que salen
// del tronco de una versión numeran sus cambios aparte: en ninguna de las dos se avisa.
func (s *Server) fixReleasedNotice(ctx context.Context, p store.Project, rel releases.Release) {
	if !rel.OnPrincipal() || releases.TrunkName(rel.PrevTrunk) != releases.TrunkName("") || rel.PrevTx == 0 || rel.PrevTx >= rel.Tx {
		return
	}
	err := s.relWatches().FixesReleased(ctx, p, relwatch.Fixes{Tag: rel.Tag, AfterTx: rel.PrevTx, ToTx: rel.Tx,
		Prerelease: rel.Prerelease, Author: rel.CreatedBy})
	if err != nil {
		slog.WarnContext(ctx, "versiones: quedan avisos de arreglos pendientes", "proyecto", p.ID, "versión", rel.Tag, "error", err)
	}
}
