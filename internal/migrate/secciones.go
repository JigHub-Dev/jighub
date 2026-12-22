package migrate

// Una organización puede hacer que sus proyectos nazcan con secciones apagadas (docs/diseno/ajustes-de-proyectos-nuevos.md). En
// un proyecto que crea la propia migración, la sección para la que el origen trae contenido se deja encendida: apagada, los
// issues y la wiki quedarían escondidos y las discusiones no se traerían. En un proyecto que ya existía no se toca nada.

import (
	"context"
	"fmt"
	"slices"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

// bornOff dice si la sección está apagada en un proyecto que creó esta migración porque así nacen los de su organización.
func (r *runner) bornOff(ctx context.Context, s secciones.Section) (store.Project, bool, error) {
	if r.m.Target != TargetNew {
		return store.Project{}, false, nil
	}
	p, err := r.s.Q.GetProjectByID(ctx, r.proj.ID)
	if err != nil || !secciones.Off(p, s) {
		return p, false, err
	}
	d, err := accounts.NewProjectDefaultsOfOrg(ctx, r.s.Q, p.OrgID)
	return p, slices.Contains(d.SectionsOff, s), err
}

// openSection enciende una sección que nació apagada y lo dice en el resumen de la pieza y en la bitácora.
func (r *runner) openSection(ctx context.Context, pr *progress, s secciones.Section) error {
	p, off, err := r.bornOff(ctx, s)
	if err != nil || !off {
		return err
	}
	issuesOff, wikiOff, discussionsOn := p.IssuesOff, p.WikiOff, p.DiscussionsOn
	switch s {
	case secciones.Issues:
		issuesOff = false
	case secciones.Wiki:
		wikiOff = false
	case secciones.Discussions:
		discussionsOn = true
	}
	err = r.s.inTx(ctx, func(q *store.Queries) error {
		if _, err := q.SetProjectSections(ctx, store.SetProjectSectionsParams{ID: p.ID, IssuesOff: issuesOff, WikiOff: wikiOff, DiscussionsOn: discussionsOn}); err != nil {
			return err
		}
		ev := audit.Event{OrgID: &p.OrgID, Action: audit.ProjectSections, ResourceKind: "project", ResourceID: p.Slug,
			Detail: map[string]any{"encendida": string(s), "motivo": "la migración trae contenido"}}
		if r.user != nil {
			ev = ev.By(authz.Actor{ID: *r.user})
		}
		return audit.Write(ctx, q, ev)
	})
	if err != nil {
		return err
	}
	pr.opened = fmt.Sprintf("Se dejó encendida la sección «%s», que nacía apagada en la organización, porque la migración le trae contenido", s.Name())
	r.s.note(ctx, r.m.ID, "%s.", pr.opened)
	return nil
}
