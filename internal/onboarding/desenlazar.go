package onboarding

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// ActProjectPushUnlinked: el proyecto se desenlazó de su origen de `jig push`. No es el enlace de jighub con jig
// (`project.jig.unlinked`).
const ActProjectPushUnlinked = "project.push_unlinked"

// Unlink desenlaza un proyecto de su origen (`jig push`): en jig deja de recibir subidas y admite cambios propios. No tiene
// vuelta atrás: quien pide es dueño, es una persona y escribe el nombre.
func (s *Service) Unlink(ctx context.Context, c accounts.Caller, p store.Project, typed string) error {
	if c.Actor.Kind == "agent" || !s.Authz.Can(ctx, c.Actor, authz.ProjectArchive, authz.ProjectRes(p)) {
		return s.denied(ctx, c, p, authz.ProjectArchive)
	}
	if strings.TrimSpace(typed) != p.Slug {
		return invalid("Para desenlazar, escribe el nombre del proyecto exactamente: «%s».", p.Slug)
	}
	jd, ok := s.JD.(interface {
		Unlink(context.Context, string) error
	})
	if !ok {
		return conflict("No se desenlazó nada: esta instalación no sabe desenlazar.")
	}
	ctx = context.WithoutCancel(ctx) // cerrar la pestaña no lo corta a medias
	info, err := s.JD.ProjectInfo(ctx, p.JigdProject)
	if err != nil {
		slog.Warn("desenlazar: no se pudo comprobar qué hay en jig", "proyecto", p.JigdProject, "error", err)
		return conflict("No se desenlazó nada: el proyecto no contesta. Vuelve a intentarlo en unos minutos.")
	}
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil || !accounts.SameJigPrint(p, accounts.JigPrint{ID: info.ProjectID, CreatedMs: info.CreatedUnixMs}) {
		return conflict("No se desenlazó nada: primero hay que decidir si «%s» de jig es el mismo proyecto.", p.JigdProject)
	}
	rows, err := s.Q.ListProjectsByJigdName(rls.Maintenance(ctx, "desenlazar en jig afecta a toda organización que lo tenga registrado"), p.JigdProject)
	if err != nil {
		return err
	}
	// En jig es un solo proyecto aunque lo tengan registrado varias organizaciones: hace falta ser dueño de todas.
	orgs := map[uuid.UUID]string{p.OrgID: p.Slug}
	for _, row := range rows {
		if row.OrgID == p.OrgID || row.JigdDoubtMs != nil {
			continue
		}
		if !s.Authz.Can(rls.WithOrg(ctx, row.OrgID), c.Actor, authz.OrgSettings, authz.OrgRes(row.OrgID)) {
			return conflict("Otra organización también tiene registrado «%s» de jig: solo puede desenlazarlo quien sea dueño de las dos.", p.JigdProject)
		}
		orgs[row.OrgID] = row.Slug
	}
	err = jd.Unlink(jigd.WithIdentity(ctx, jigd.Identity{Handle: c.Actor.Handle}), p.JigdProject)
	switch {
	case errors.Is(err, jigd.ErrNotUnlinkable):
		return conflict("No se desenlazó nada: el proyecto no está enlazado a un origen, o su servidor de jig todavía no sabe desenlazar.")
	case jigd.MaybeDone(err), errors.Is(err, jigd.ErrUnavailable):
		return err
	case err != nil:
		return conflict("No se desenlazó nada. %s", jigd.Plain(err))
	}
	slog.Warn("proyecto desenlazado de su origen", "proyecto", p.JigdProject, "por", c.Actor.Handle)
	for org, slug := range orgs {
		err := s.tx(rls.WithOrg(ctx, org), &org, func(q *store.Queries) error {
			return audit.Write(ctx, q, audit.Event{OrgID: &org, Action: ActProjectPushUnlinked, ResourceKind: "project", ResourceID: slug, IP: c.IP,
				Detail: map[string]any{"jigd": p.JigdProject}}.By(c.Actor))
		})
		if err != nil {
			return fmt.Errorf("«%s» ya está desenlazado pero no se pudo apuntar en la auditoría: %w", p.JigdProject, err)
		}
	}
	return nil
}
