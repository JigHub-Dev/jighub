package accounts

// Referencias automáticas de una organización (docs/diseno/referencias-automaticas.md): valen en todos sus proyectos; la de un
// proyecto con el mismo prefijo gana. Las ven y las cambian los dueños (quien es de la organización las lee por la API).

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/md"
	"jighub/internal/store"
)

var errNoOrgAutolink = notFound("Esa referencia ya no está en la organización. Vuelve a cargar la página.")

// OrgAutolinks son las referencias de la organización, para quien la administra.
func (s *Service) OrgAutolinks(ctx context.Context, c Caller, org store.Organization) ([]store.ListOrgAutolinksRow, error) {
	if err := s.must(ctx, c, authz.OrgSettings, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return nil, err
	}
	return s.q.ListOrgAutolinks(ctx, org.ID)
}

// writeOrgAutolinks corre un cambio de las referencias de org: solo un dueño con su sesión, y de uno en uno.
func (s *Service) writeOrgAutolinks(ctx context.Context, c Caller, org store.Organization, fn func(ctx context.Context, q *store.Queries) error) error {
	res := authz.OrgRes(org.ID)
	if err := s.must(ctx, c, authz.OrgSettings, res, &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if c.Actor.Token != nil || !c.Actor.IsHuman() {
		return forbidden("Las referencias de la organización se cambian con tu sesión en la web, no con un token.")
	}
	can := s.allowed(c, authz.OrgSettings, res, org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, []uuid.UUID{c.Actor.ID}, func(ctx context.Context, q *store.Queries) error {
		if _, err := q.LockOrgForQuota(ctx, org.ID); err != nil { // dos cambios a la vez no pasan del tope ni repiten prefijo
			return err
		}
		return fn(ctx, q)
	})
}

// AddOrgAutolink añade una referencia a la organización.
func (s *Service) AddOrgAutolink(ctx context.Context, c Caller, org store.Organization, prefix, tmpl string) error {
	return s.writeOrgAutolinks(ctx, c, org, func(ctx context.Context, q *store.Queries) error {
		prefix, tmpl, err := checkedAutolink(prefix, tmpl)
		if err != nil {
			return err
		}
		have, err := q.ListOrgAutolinks(ctx, org.ID)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(have, func(l store.ListOrgAutolinksRow) bool { return l.Prefix == prefix }) {
			return conflict("La organización ya tiene una referencia con el prefijo %s. Edítala para cambiar su dirección.", prefix)
		}
		if len(have) >= md.MaxOrgAutolinks {
			return conflict("La organización ya tiene %d referencias automáticas, que son el máximo. Quita alguna para añadir otra.", md.MaxOrgAutolinks)
		}
		by := c.Actor.ID
		if _, err := q.InsertOrgAutolink(ctx, store.InsertOrgAutolinkParams{OrgID: org.ID, Prefix: prefix, UrlTemplate: tmpl, CreatedBy: &by}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgAutolinkAdded, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"prefijo": prefix, "dirección": tmpl}}.By(c.Actor))
	})
}

// UpdateOrgAutolink cambia una referencia de la organización sin quitarla.
func (s *Service) UpdateOrgAutolink(ctx context.Context, c Caller, org store.Organization, id uuid.UUID, prefix, tmpl string) error {
	return s.writeOrgAutolinks(ctx, c, org, func(ctx context.Context, q *store.Queries) error {
		have, err := q.ListOrgAutolinks(ctx, org.ID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(have, func(l store.ListOrgAutolinksRow) bool { return l.ID == id })
		if i < 0 {
			return errNoOrgAutolink
		}
		old := have[i]
		newPrefix, newTmpl, err := checkedAutolink(prefix, tmpl)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(have, func(l store.ListOrgAutolinksRow) bool { return l.ID != id && l.Prefix == newPrefix }) {
			return conflict("La organización ya tiene otra referencia con el prefijo %s.", newPrefix)
		}
		if newPrefix == old.Prefix && newTmpl == old.UrlTemplate {
			return nil
		}
		if _, err := q.UpdateOrgAutolink(ctx, store.UpdateOrgAutolinkParams{OrgID: org.ID, ID: id, Prefix: newPrefix, UrlTemplate: newTmpl}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgAutolinkChanged, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: autolinkChange(old.Prefix, old.UrlTemplate, newPrefix, newTmpl)}.By(c.Actor))
	})
}

// RemoveOrgAutolink quita una referencia de la organización.
func (s *Service) RemoveOrgAutolink(ctx context.Context, c Caller, org store.Organization, id uuid.UUID) error {
	return s.writeOrgAutolinks(ctx, c, org, func(ctx context.Context, q *store.Queries) error {
		gone, err := q.DeleteOrgAutolink(ctx, store.DeleteOrgAutolinkParams{OrgID: org.ID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoOrgAutolink
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgAutolinkRemoved, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"prefijo": gone.Prefix, "dirección": gone.UrlTemplate}}.By(c.Actor))
	})
}
