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
	"jighub/internal/textos"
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
		return textos.EntregaAConFrase(invalid("%s", textos.EntregaBDesenlazaEscribe.T(textos.EntregaAES(), p.Slug)),
			func(ctx context.Context) string { return textos.EntregaBDesenlazaEscribe.T(ctx, p.Slug) })
	}
	jd, ok := s.JD.(interface {
		Unlink(context.Context, string) error
	})
	if !ok {
		return conflictB(textos.EntregaBDesenlazaNoSabe)
	}
	ctx = context.WithoutCancel(ctx) // cerrar la pestaña no lo corta a medias
	info, err := s.JD.ProjectInfo(ctx, p.JigdProject)
	if err != nil {
		slog.Warn("desenlazar: no se pudo comprobar qué hay en jig", "proyecto", p.JigdProject, "error", err)
		return conflictB(textos.EntregaBDesenlazaNoContesta)
	}
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil || !accounts.SameJigPrint(p, accounts.JigPrint{ID: info.ProjectID, CreatedMs: info.CreatedUnixMs}) {
		return textos.EntregaAConFrase(conflict("%s", textos.EntregaBDesenlazaDecide.T(textos.EntregaAES(), p.JigdProject)),
			func(ctx context.Context) string { return textos.EntregaBDesenlazaDecide.T(ctx, p.JigdProject) })
	}
	rows, err := s.Q.ListProjectsByJigdName(rls.Maintenance(ctx, "desenlazar en jig afecta a toda organización que lo tenga registrado"), p.JigdProject) // idioma: no (registro)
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
			return textos.EntregaAConFrase(conflict("%s", textos.EntregaBDesenlazaOtraOrg.T(textos.EntregaAES(), p.JigdProject)),
				func(ctx context.Context) string { return textos.EntregaBDesenlazaOtraOrg.T(ctx, p.JigdProject) })
		}
		orgs[row.OrgID] = row.Slug
	}
	err = jd.Unlink(jigd.WithIdentity(ctx, jigd.Identity{Handle: c.Actor.Handle}), p.JigdProject)
	switch {
	case errors.Is(err, jigd.ErrNotUnlinkable):
		return conflictB(textos.EntregaBDesenlazaSinOrigen)
	case jigd.MaybeDone(err), errors.Is(err, jigd.ErrUnavailable):
		return err
	case err != nil:
		why := jigd.Plain(err)
		return textos.EntregaAConFrase(conflict("%s", textos.EntregaBDesenlazaNada.T(textos.EntregaAES(), why)),
			func(ctx context.Context) string { return textos.EntregaBDesenlazaNada.T(ctx, why) })
	}
	slog.Warn("proyecto desenlazado de su origen", "proyecto", p.JigdProject, "por", c.Actor.Handle)
	for org, slug := range orgs {
		err := s.tx(rls.WithOrg(ctx, org), &org, func(q *store.Queries) error {
			return audit.Write(ctx, q, audit.Event{OrgID: &org, Action: ActProjectPushUnlinked, ResourceKind: "project", ResourceID: slug, IP: c.IP,
				Detail: map[string]any{"jigd": p.JigdProject}}.By(c.Actor))
		})
		if err != nil {
			return fmt.Errorf("«%s» ya está desenlazado pero no se pudo apuntar en la auditoría: %w", p.JigdProject, err) // idioma: no (fallo interno)
		}
	}
	return nil
}
