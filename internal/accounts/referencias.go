package accounts

// Referencias automáticas de un proyecto (docs/diseno/referencias-automaticas.md): quien administra el proyecto dice que un
// prefijo seguido de un número enlaza a una dirección de fuera. Qué vale lo decide md.CheckAutolink.

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// ProjectAutolinks son las referencias automáticas del proyecto, para quien las administra.
func (s *Service) ProjectAutolinks(ctx context.Context, c Caller, p store.Project) ([]store.ListProjectAutolinksRow, error) {
	if err := s.must(ctx, c, authz.ProjectSettings, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return nil, err
	}
	return s.q.ListProjectAutolinks(ctx, p.ID)
}

// checkedAutolink recorta lo escrito y dice si vale.
func checkedAutolink(prefix, tmpl string) (string, string, error) {
	prefix, tmpl = strings.TrimSpace(prefix), strings.TrimSpace(tmpl)
	if err := md.CheckAutolink(prefix, tmpl); err != nil {
		d, _ := campoerr.De(err) // md dice si es el prefijo o la dirección
		return "", "", atField(errVisto(KindInvalid, func(ctx context.Context) string { return idioma.Mensaje(ctx, err) }), d)
	}
	return prefix, tmpl, nil
}

// autolinkChange es el detalle de auditoría de una edición.
func autolinkChange(oldPrefix, oldTmpl, prefix, tmpl string) map[string]any {
	return map[string]any{
		"antes":   map[string]any{"prefijo": oldPrefix, "dirección": oldTmpl}, // idioma: no, auditoría
		"después": map[string]any{"prefijo": prefix, "dirección": tmpl},       // idioma: no, auditoría
	}
}

// AddProjectAutolink añade una referencia automática. Un prefijo no se repite: para cambiar su dirección se edita la regla.
func (s *Service) AddProjectAutolink(ctx context.Context, c Caller, p store.Project, prefix, tmpl string) (store.InsertProjectAutolinkRow, error) {
	var out store.InsertProjectAutolinkRow
	if err := s.must(ctx, c, authz.ProjectSettings, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return out, err
	}
	prefix, tmpl, err := checkedAutolink(prefix, tmpl)
	if err != nil {
		return out, err
	}
	err = s.tx(ctx, &p.OrgID, func(q *store.Queries) (err error) {
		if _, err := q.LockOrgForQuota(ctx, p.OrgID); err != nil { // dos altas a la vez no pasan del tope
			return err
		}
		have, err := q.ListProjectAutolinks(ctx, p.ID)
		if err != nil {
			return err
		}
		for _, l := range have {
			if l.Prefix == prefix {
				return errCon1(KindConflict, textos.OrgHRefPrefijoRepetidoEdita, prefix)
			}
		}
		if len(have) >= md.MaxAutolinks {
			return errCon1(KindConflict, textos.OrgHRefMaximo, md.MaxAutolinks)
		}
		by := c.Actor.ID
		if out, err = q.InsertProjectAutolink(ctx, store.InsertProjectAutolinkParams{ProjectID: p.ID, Prefix: prefix, UrlTemplate: tmpl, CreatedBy: &by}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectAutolinkAdded, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"prefijo": prefix, "dirección": tmpl}}.By(c.Actor)) // idioma: no, auditoría
	})
	return out, err
}

// UpdateProjectAutolink cambia una referencia del proyecto sin quitarla. Lo que llegue vacío se queda como estaba.
func (s *Service) UpdateProjectAutolink(ctx context.Context, c Caller, p store.Project, id uuid.UUID, prefix, tmpl string) (store.UpdateProjectAutolinkRow, error) {
	var out store.UpdateProjectAutolinkRow
	if err := s.must(ctx, c, authz.ProjectSettings, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return out, err
	}
	err := s.tx(ctx, &p.OrgID, func(q *store.Queries) error {
		if _, err := q.LockOrgForQuota(ctx, p.OrgID); err != nil { // dos cambios a la vez no dejan el prefijo repetido
			return err
		}
		have, err := q.ListProjectAutolinks(ctx, p.ID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(have, func(l store.ListProjectAutolinksRow) bool { return l.ID == id })
		if i < 0 {
			return errFijo(KindNotFound, textos.OrgHRefYaNoEsta)
		}
		old := have[i]
		newPrefix, newTmpl, err := checkedAutolink(cmp.Or(strings.TrimSpace(prefix), old.Prefix), cmp.Or(strings.TrimSpace(tmpl), old.UrlTemplate))
		if err != nil {
			return err
		}
		if slices.ContainsFunc(have, func(l store.ListProjectAutolinksRow) bool { return l.ID != id && l.Prefix == newPrefix }) {
			return errCon1(KindConflict, textos.OrgHRefPrefijoRepetido, newPrefix)
		}
		if newPrefix == old.Prefix && newTmpl == old.UrlTemplate {
			out = store.UpdateProjectAutolinkRow{ID: old.ID, Prefix: old.Prefix, UrlTemplate: old.UrlTemplate}
			return nil
		}
		if out, err = q.UpdateProjectAutolink(ctx, store.UpdateProjectAutolinkParams{ProjectID: p.ID, ID: id, Prefix: newPrefix, UrlTemplate: newTmpl}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectAutolinkChanged, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: autolinkChange(old.Prefix, old.UrlTemplate, newPrefix, newTmpl)}.By(c.Actor))
	})
	return out, err
}

// RemoveProjectAutolink quita una referencia automática del proyecto.
func (s *Service) RemoveProjectAutolink(ctx context.Context, c Caller, p store.Project, id uuid.UUID) error {
	if err := s.must(ctx, c, authz.ProjectSettings, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return err
	}
	return s.tx(ctx, &p.OrgID, func(q *store.Queries) error {
		gone, err := q.DeleteProjectAutolink(ctx, store.DeleteProjectAutolinkParams{ProjectID: p.ID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return errFijo(KindNotFound, textos.OrgHRefYaNoEsta)
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectAutolinkRemoved, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"prefijo": gone.Prefix, "dirección": gone.UrlTemplate}}.By(c.Actor)) // idioma: no, auditoría
	})
}
