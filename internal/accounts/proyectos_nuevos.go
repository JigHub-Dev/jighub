package accounts

// Ajustes de una organización para sus proyectos nuevos (docs/diseno/ajustes-de-proyectos-nuevos.md): la visibilidad que se
// propone, el juego de etiquetas con el que nacen y las secciones que nacen apagadas. Las etiquetas y las secciones las pone la
// base al crear la fila del proyecto.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/labels"
	"jighub/internal/politica"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// NewProjectDefaults es lo que una organización tiene puesto para sus proyectos nuevos. Vacío, nada.
type NewProjectDefaults struct {
	Visibility string // "", private, internal o public
	Labels     []labels.Input
	// SectionsOff son las secciones que nacen apagadas. Se leen en el orden de optionalSections.
	SectionsOff []secciones.Section
}

// optionalSections son las secciones que se pueden apagar, en el orden en que se guardan y se listan.
var optionalSections = []secciones.Section{secciones.Issues, secciones.Wiki, secciones.Discussions}

// optionalSectionKeys son optionalSections como se piden en la API.
func optionalSectionKeys() []string {
	keys := make([]string, len(optionalSections))
	for i, x := range optionalSections {
		if keys[i] = string(x); x == secciones.Discussions {
			keys[i] = "discussions"
		}
	}
	return keys
}

// NewProjectDefaultsOfOrg lee los ajustes; sin fila, ninguno.
func NewProjectDefaultsOfOrg(ctx context.Context, q store.Querier, org uuid.UUID) (NewProjectDefaults, error) {
	row, err := q.GetOrgNewProjectSettings(ctx, org)
	if errors.Is(err, pgx.ErrNoRows) {
		return NewProjectDefaults{}, nil
	}
	if err != nil {
		return NewProjectDefaults{}, err
	}
	out := NewProjectDefaults{Visibility: row.Visibility}
	for i, off := range []bool{row.IssuesOff, row.WikiOff, row.DiscussionsOff} { // en el orden de optionalSections
		if off {
			out.SectionsOff = append(out.SectionsOff, optionalSections[i])
		}
	}
	if err := json.Unmarshal(row.Labels, &out.Labels); err != nil {
		return NewProjectDefaults{}, err
	}
	return out, nil
}

// DefaultVisibility es la visibilidad que se propone en un proyecto nuevo de org, rebajada hasta que la organización la admita
// (organización privada y reglas). Vacía si la organización no tiene ninguna puesta. Quien copia o trae un origen la rebaja
// además hasta la de ese origen.
func DefaultVisibility(ctx context.Context, q store.Querier, org store.Organization) (string, error) {
	d, err := NewProjectDefaultsOfOrg(ctx, q, org.ID)
	if err != nil || d.Visibility == "" {
		return "", err
	}
	rules, err := RulesOfOrg(ctx, q, org.ID)
	if err != nil {
		return "", err
	}
	most, err := politica.MaxVisibility(ctx, q)
	if err != nil {
		return "", err
	}
	instance := politica.Limits{MaxVisibility: most}
	for _, v := range []string{authz.VisPublic, authz.VisInternal} {
		if visibilityRank(v) <= visibilityRank(d.Visibility) && CheckOrgAllows(org, v) == nil && VisibilityAllowed(rules, v) && instance.Allows(v) {
			return v, nil
		}
	}
	return authz.VisPrivate, nil
}

// SetNewProjectDefaults guarda los ajustes. Solo dueños con su sesión, o con org.defaults (ajustes_org_credencial.go), que
// no puede proponer una visibilidad más abierta que la que haya. No cambia ningún proyecto que ya exista.
func (s *Service) SetNewProjectDefaults(ctx context.Context, c Caller, org store.Organization, in NewProjectDefaults) error {
	res := authz.OrgRes(org.ID)
	act, err := orgDefaultsAct(c, org.ID)
	if err != nil {
		return err
	}
	if err := s.must(ctx, c, act, res, &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if in.Visibility != "" {
		if err := checkVisibility(in.Visibility); err != nil {
			return err
		}
	}
	// Se vuelven a validar aquí: quien llama puede no haber pasado por ParseSet.
	set, err := labels.ParseSet(labels.FormatSet(in.Labels))
	if err != nil {
		return atField(errVisto(KindInvalid, func(ctx context.Context) string {
			return textos.OrganizacionesEtiquetasNoValen.T(ctx, textos.IssuesEMensaje(ctx, err))
		}), badNewLabels)
	}
	raw, err := json.Marshal(set)
	if err != nil {
		return err
	}
	for _, x := range in.SectionsOff {
		if !slices.Contains(optionalSections, x) {
			return atField(errVisto(KindInvalid, func(ctx context.Context) string {
				return textos.OrgENoExisteSeccion.T(ctx, string(x), strings.Join(optionalSectionKeys(), ", "))
			}), badNewSections)
		}
	}
	var off []secciones.Section // en orden y sin repetir
	for _, x := range optionalSections {
		if slices.Contains(in.SectionsOff, x) {
			off = append(off, x)
		}
	}
	can := s.allowed(c, act, res, org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, []uuid.UUID{c.Actor.ID}, func(ctx context.Context, q *store.Queries) error {
		if _, err := q.LockOrgForQuota(ctx, org.ID); err != nil { // nadie cambia las reglas ni la organización mientras tanto
			return err
		}
		fresh, err := q.GetOrg(ctx, org.ID)
		if err != nil {
			return err
		}
		if in.Visibility != "" { // lo que la organización no admite no se guarda: se dice por qué
			if err := CheckOrgAllows(fresh, in.Visibility); err != nil {
				return err
			}
			if err := CheckVisibilityRule(ctx, q, org.ID, in.Visibility); err != nil {
				return err
			}
		}
		before, err := NewProjectDefaultsOfOrg(ctx, q, org.ID)
		if err != nil {
			return err
		}
		open := func(v string) int { return visibilityRank(cmp.Or(v, authz.VisPrivate)) }
		if c.Actor.Token != nil && open(in.Visibility) > open(before.Visibility) {
			return errFijo(KindForbidden, textos.OrgEVisibilidadEnLaWeb)
		}
		by := c.Actor.ID
		if _, err := q.UpsertOrgNewProjectSettings(ctx, store.UpsertOrgNewProjectSettingsParams{OrgID: org.ID, Visibility: in.Visibility, Labels: raw, UpdatedBy: &by,
			IssuesOff: slices.Contains(off, secciones.Issues), WikiOff: slices.Contains(off, secciones.Wiki), DiscussionsOff: slices.Contains(off, secciones.Discussions)}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgNewProjectsChanged, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{
				"antes":   map[string]any{"visibilidad": before.Visibility, "etiquetas": len(before.Labels), "secciones_apagadas": before.SectionsOff},
				"después": map[string]any{"visibilidad": in.Visibility, "etiquetas": len(set), "secciones_apagadas": off}, // idioma: no (auditoría)
			}}.By(c.Actor))
	})
}
