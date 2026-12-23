package accounts

// Discusiones de la organización (docs/COMUNIDAD-WEB.md): salen de un proyecto suyo. Aquí solo se elige cuál y se pregunta
// quién lo puede ver; leer, escribir y moderar es lo del proyecto.

import (
	"context"
	"errors"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// OrgDiscussionsProject es el proyecto del que salen las discusiones de org, solo si actor puede leerlo y las tiene
// encendidas. Con false no se enseña nada: ni enlace, ni títulos, ni que hay un proyecto elegido.
func OrgDiscussionsProject(ctx context.Context, q store.Querier, az *authz.Authorizer, org store.Organization, actor authz.Actor) (store.Project, bool) {
	ctx = rls.WithOrg(ctx, org.ID)
	row, err := q.GetOrgDiscussions(ctx, org.ID)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.ErrorContext(ctx, "discusiones de la organización: no se pudo leer la elección", "error", err)
		}
		return store.Project{}, false
	}
	p, err := q.GetProjectByID(ctx, row.ProjectID)
	if err != nil || p.OrgID != org.ID || p.ArchivedAt.Valid || p.JigdDoubtMs != nil || !p.DiscussionsOn ||
		!az.Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(p)) {
		return store.Project{}, false
	}
	return p, true
}

// SetOrgDiscussions elige de qué proyecto salen las discusiones de la organización; con nil deja de haberlas. Solo dueños con
// su sesión o con org.defaults (ajustes_org_credencial.go).
func (s *Service) SetOrgDiscussions(ctx context.Context, c Caller, org store.Organization, project *uuid.UUID) error {
	res := authz.OrgRes(org.ID)
	act, err := orgDefaultsAct(c, org.ID)
	if err != nil {
		return err
	}
	if err := s.must(ctx, c, act, res, &org.ID, "org", org.Slug); err != nil {
		return err
	}
	can := s.allowed(c, act, res, org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, []uuid.UUID{c.Actor.ID}, func(ctx context.Context, q *store.Queries) error {
		var current uuid.UUID
		before := ""
		row, err := q.GetOrgDiscussions(ctx, org.ID)
		switch {
		case err == nil:
			current = row.ProjectID
			if p, err := q.GetProjectByID(ctx, current); err == nil {
				before = p.Slug
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		after := ""
		if project == nil {
			if current == uuid.Nil {
				return nil
			}
			if err := q.DeleteOrgDiscussions(ctx, org.ID); err != nil {
				return err
			}
		} else {
			if *project == current {
				return nil
			}
			p, err := q.GetProjectByID(ctx, *project)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && p.OrgID != org.ID {
				return atField(invalid("Ese proyecto no es de la organización."), badOrgTalks)
			}
			if err != nil {
				return err
			}
			switch {
			case p.ArchivedAt.Valid:
				return atField(invalid("Ese proyecto está archivado: reábrelo o elige otro."), badOrgTalks)
			case p.JigdDoubtMs != nil:
				return errInDoubt
			case !p.DiscussionsOn:
				return atField(invalid("Ese proyecto tiene las discusiones apagadas: enciéndelas en sus ajustes, en Secciones."), badOrgTalks)
			}
			by := c.Actor.ID
			if err := q.UpsertOrgDiscussions(ctx, store.UpsertOrgDiscussionsParams{OrgID: org.ID, ProjectID: p.ID, UpdatedBy: &by}); err != nil {
				return err
			}
			after = p.Slug
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgDiscussionsChanged, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"antes": before, "después": after}}.By(c.Actor))
	})
}
