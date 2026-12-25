package accounts

import (
	"context"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// SetProjectSections enciende o apaga las secciones opcionales (docs/diseno/secciones-del-proyecto.md), sin tocar lo que está
// en solo lectura.
func (s *Service) SetProjectSections(ctx context.Context, c Caller, p store.Project, issues, wiki, discussions bool) (store.Project, error) {
	return s.SaveProjectSections(ctx, c, p, issues, wiki, discussions, p.WikiReadOnly, p.DiscussionsReadOnly)
}

// SaveProjectSections guarda de una vez las secciones encendidas y la wiki y las discusiones en solo lectura: entra todo o
// nada. No borra nada: lo escrito queda guardado y vuelve al encenderlas. Pide project.settings. A un agente, además,
// project.sections marcado (él y quien responde por él), y no enciende una que guarde contenido: volver a enseñarlo lo pide una
// persona.
func (s *Service) SaveProjectSections(ctx context.Context, c Caller, p store.Project, issues, wiki, discussions, wikiReadOnly, discussionsReadOnly bool) (store.Project, error) {
	if err := s.must(ctx, c, authz.ProjectSettings, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return p, err
	}
	agent := !c.Actor.IsHuman()
	if agent {
		if err := s.must(ctx, c, authz.ProjectSections, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
			return p, err
		}
	}
	sections := issues != !p.IssuesOff || wiki != !p.WikiOff || discussions != p.DiscussionsOn
	locks := wikiReadOnly != p.WikiReadOnly || discussionsReadOnly != p.DiscussionsReadOnly
	if !sections && !locks {
		return p, nil
	}
	var out store.Project
	err := s.tx(ctx, &p.OrgID, func(q *store.Queries) (err error) {
		if sections {
			if agent {
				if err := revealsNothing(ctx, q, p, issues, wiki, discussions); err != nil {
					return err
				}
			}
			if out, err = q.SetProjectSections(ctx, store.SetProjectSectionsParams{ID: p.ID, IssuesOff: !issues, WikiOff: !wiki, DiscussionsOn: discussions}); err != nil {
				return err
			}
			if err := audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectSections, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
				Detail: map[string]any{"issues": issues, "wiki": wiki, "discusiones": discussions}}.By(c.Actor)); err != nil {
				return err
			}
		}
		if !locks {
			return nil
		}
		if out, err = q.SetProjectReadOnly(ctx, store.SetProjectReadOnlyParams{ID: p.ID, WikiReadOnly: wikiReadOnly, DiscussionsReadOnly: discussionsReadOnly}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectSections, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"wiki_solo_lectura": wikiReadOnly, "discusiones_solo_lectura": discussionsReadOnly}}.By(c.Actor))
	})
	if err != nil {
		return p, err
	}
	return out, nil
}
