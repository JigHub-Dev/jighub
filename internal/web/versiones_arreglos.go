package web

// «Tu arreglo salió en una versión»: al publicar, quien abrió cada issue que corrigen los cambios que estrena la versión recibe
// un aviso. Sirve donde no hay entornos y a quien reportó sin ser del proyecto (despliegues_arreglos.go).

import (
	"context"
	"log/slog"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/deployments"
	"jighub/internal/releases"
	"jighub/internal/store"
)

// maxReleaseFixNotices acota los avisos de una sola versión.
const maxReleaseFixNotices = 200

// fixReleasedNotice mira (versión anterior, esta] de principal. En la primera versión no se sabe qué es nuevo, y las que salen
// del tronco de una versión numeran sus cambios aparte: en ninguna de las dos se avisa.
func (s *Server) fixReleasedNotice(ctx context.Context, p store.Project, rel releases.Release) {
	if !rel.OnPrincipal() || releases.TrunkName(rel.PrevTrunk) != releases.TrunkName("") || rel.PrevTx == 0 || rel.PrevTx >= rel.Tx {
		return
	}
	rows, err := s.q.ListIssuesOfLands(ctx, store.ListIssuesOfLandsParams{ProjectID: p.ID, AfterTx: int64(rel.PrevTx), ToTx: int64(rel.Tx)})
	if err != nil {
		slog.WarnContext(ctx, "versiones: no se pudieron leer los arreglos", "error", err)
		return
	}
	if len(rows) == 0 {
		return
	}
	reverts, err := s.q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: p.ID, Since: int64(rel.PrevTx) + 1})
	if err != nil {
		slog.WarnContext(ctx, "versiones: no se pudo saber qué arreglos se revirtieron", "error", err)
		return
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		slog.WarnContext(ctx, "versiones: sin organización para el aviso", "error", err)
		return
	}
	cp := conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: org.Slug, Slug: p.Slug}
	seen := map[int32]bool{}
	watches := s.relWatches()
	for _, r := range rows {
		if seen[r.Number] || r.State != "closed" || len(seen) >= maxReleaseFixNotices || deployments.Undone(reverts, uint64(r.Tx), rel.Tx) {
			continue
		}
		seen[r.Number] = true
		to, handle, ok := s.issueReporter(ctx, cp, int(r.Number))
		if !ok || handle == rel.CreatedBy {
			continue
		}
		if err := watches.FixReleased(ctx, p, to, int(r.Number), rel.Tag, rel.Prerelease); err != nil {
			slog.WarnContext(ctx, "versiones: no se pudo avisar del arreglo", "issue", r.Number, "error", err)
		}
	}
}

// issueReporter es la persona a quien contarle lo de un issue: quien lo abrió o, si fue un agente, quien responde por él.
func (s *Server) issueReporter(ctx context.Context, cp conv.Project, number int) (uuid.UUID, string, bool) {
	i, err := s.issues.Get(ctx, cp, number)
	if err != nil || i.AuthorID == nil {
		return uuid.Nil, "", false
	}
	u, err := s.q.GetUser(ctx, *i.AuthorID)
	if err == nil && u.Kind == "agent" {
		if u.ResponsibleUserID == nil {
			return uuid.Nil, "", false
		}
		u, err = s.q.GetUser(ctx, *u.ResponsibleUserID)
	}
	if err != nil {
		return uuid.Nil, "", false
	}
	return u.ID, u.Handle, true
}
