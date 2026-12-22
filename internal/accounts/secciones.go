package accounts

import (
	"context"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// SetProjectSections enciende o apaga las secciones opcionales (docs/diseno/secciones-del-proyecto.md). No borra nada: lo
// escrito queda guardado y vuelve al encenderlas. Pide project.settings y una persona: las discusiones ya se apagaban en
// Ajustes → Presentación, que los agentes no cambian.
func (s *Service) SetProjectSections(ctx context.Context, c Caller, p store.Project, issues, wiki, discussions bool) (store.Project, error) {
	if err := s.must(ctx, c, authz.ProjectSettings, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return p, err
	}
	if !c.Actor.IsHuman() {
		return p, forbidden("Las secciones las cambia una persona que administra el proyecto.")
	}
	if issues == !p.IssuesOff && wiki == !p.WikiOff && discussions == p.DiscussionsOn {
		return p, nil
	}
	var out store.Project
	err := s.tx(ctx, &p.OrgID, func(q *store.Queries) (err error) {
		if out, err = q.SetProjectSections(ctx, store.SetProjectSectionsParams{ID: p.ID, IssuesOff: !issues, WikiOff: !wiki, DiscussionsOn: discussions}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectSections, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"issues": issues, "wiki": wiki, "discusiones": discussions}}.By(c.Actor))
	})
	if err != nil {
		return p, err
	}
	return out, nil
}
