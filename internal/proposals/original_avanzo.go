package proposals

// El original avanzó y la propuesta que sale de un derivado choca: a quien puede traer lo nuevo a esa copia se le ofrece hacerlo.
// Traer es lo de siempre (aldia.go). Solo se mira en la vista de una propuesta, con sus comprobaciones ya hechas: no en listas.

import (
	"context"
	"log/slog"
	"slices"

	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// OriginMoved es lo que se le dice a quien puede traer.
type OriginMoved struct {
	Derived store.Project
	Org     store.Organization // la del derivado
	Behind  uint64             // cambios del original que le faltan a la copia
	Paths   []string           // los que chocan
}

// Path es «organización/proyecto» del derivado.
func (m OriginMoved) Path() string { return m.Org.Slug + "/" + m.Derived.Slug }

// OriginMoved mira las comprobaciones de pr, una propuesta de p. Es nil si no choca, si no sale de `principal` de un derivado de p,
// si la copia ya tiene lo último o si quien pide no puede leer p y traer a ella: desde fuera no se distingue cuál.
func (s *Service) OriginMoved(ctx context.Context, p store.Project, pr Proposal, checks []Check, may MayProject) *OriginMoved {
	// Traer entra en `principal`: a lo propuesto desde otro tronco del derivado no le sirve.
	// A una parte de una repartida, «lo nuevo del derivado» le traería también lo de las otras partes.
	if pr.State != StateOpen || pr.PendingApproval != "" || pr.Source == nil || pr.SplitPart || pr.Source.Trunk != "" || p.JigdDoubtMs != nil {
		return nil
	}
	i := slices.IndexFunc(checks, func(c Check) bool { return c.Name == "aplica" && c.State == "fail" && len(c.Clashes) > 0 })
	if i < 0 || !may(ctx, authz.ProjectRead, p) {
		return nil
	}
	d, err := s.q.GetProjectByID(rls.Maintenance(ctx, "propuestas: el derivado del que salió, para ofrecer traerle lo nuevo"), pr.Source.ProjectID) // idioma: no (motivo interno de RLS)
	if err != nil || d.OriginProjectID == nil || *d.OriginProjectID != p.ID || d.JigdUnlinkedName != nil || d.JigdDoubtMs != nil || d.ArchivedAt.Valid {
		return nil
	}
	there := rls.WithOrg(ctx, d.OrgID)
	if !may(there, authz.ProjectLand, d) || !Pullable(d, p) {
		return nil
	}
	synced, err := s.SyncedNow(there, d, p)
	if err != nil || synced == 0 {
		if err != nil {
			slog.WarnContext(ctx, "propuestas: no se pudo saber hasta dónde está al día un derivado", "proyecto", d.ID, "error", err)
		}
		return nil
	}
	lr, err := s.logAside(ctx, p.JigdProject, 0, 0, 1)
	if err != nil || lr.Tip <= synced {
		return nil
	}
	org, err := s.q.GetOrg(there, d.OrgID)
	if err != nil {
		return nil
	}
	out := &OriginMoved{Derived: d, Org: org, Behind: lr.Tip - synced}
	for _, c := range checks[i].Clashes {
		out.Paths = append(out.Paths, c.Path)
	}
	return out
}
