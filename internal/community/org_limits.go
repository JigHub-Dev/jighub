package community

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Límite de interacción de una organización (docs/COMUNIDAD-WEB.md «Límite de la organización»): las categorías y los plazos de los de
// proyecto (limits.go), para todos sus proyectos a la vez. El del proyecto y el de la organización se suman: basta caer en uno.

// limitParts valida lo que llega del formulario de un límite y da el plazo y los días de «recién llegados».
func limitParts(kind, duration string, newDays int) (time.Duration, int, error) {
	okKind := false
	for _, k := range LimitKinds {
		okKind = okKind || k.Key == kind
	}
	var d time.Duration
	for _, x := range LimitDurations {
		if x.Key == duration {
			d = x.D
		}
	}
	if !okKind {
		kinds := make([]string, 0, len(LimitKinds))
		for _, k := range LimitKinds {
			kinds = append(kinds, k.Key)
		}
		return 0, 0, campoerr.Con(ErrBadInput, campoerr.Dato{Field: "kind", Allowed: kinds})
	}
	if d == 0 {
		durations := make([]string, 0, len(LimitDurations))
		for _, x := range LimitDurations {
			durations = append(durations, x.Key)
		}
		return 0, 0, campoerr.Con(ErrBadInput, campoerr.Dato{Field: "duration", Allowed: durations})
	}
	if newDays == 0 {
		newDays = DefaultNewDays
	}
	if newDays < 1 || newDays > MaxNewDays {
		return 0, 0, userData(func(ctx context.Context) string { return textos.ComunidadDominioDiasCuentaNueva.T(ctx, MaxNewDays) })
	}
	return d, newDays, nil
}

func orgLimitOf(r store.OrgInteractionLimit) Limit {
	return limitOf(store.InteractionLimit{ID: r.ID, Kind: r.Kind, NewDays: r.NewDays, Reason: r.Reason, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, LiftedAt: r.LiftedAt, LiftedBy: r.LiftedBy})
}

// SetOrgLimit pone un límite a todos los proyectos de la organización: reemplaza al vigente. Quien llama ya comprobó que la dirige.
func (s *Service) SetOrgLimit(ctx context.Context, orgID uuid.UUID, by store.User, kind, duration string, newDays int, reason string) (Limit, error) {
	if by.Kind == "agent" {
		return Limit{}, userError{textos.ComunidadDominioLimitesPonen}
	}
	d, newDays, err := limitParts(kind, duration, newDays)
	if err != nil {
		return Limit{}, err
	}
	var out store.OrgInteractionLimit
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if _, err := q.LiftOrgInteractionLimits(ctx, store.LiftOrgInteractionLimitsParams{OrgID: orgID, LiftedBy: &by.ID}); err != nil {
			return err
		}
		var err error
		out, err = q.CreateOrgInteractionLimit(ctx, store.CreateOrgInteractionLimitParams{
			OrgID: orgID, Kind: kind, NewDays: int32(newDays), Reason: clip(strings.TrimSpace(reason), 300), CreatedBy: &by.ID, ExpiresAt: ts(time.Now().Add(d)),
		})
		return err
	})
	if err != nil {
		return Limit{}, err
	}
	_ = s.tellOrgLimit(ctx, orgID, kind, out.ExpiresAt.Time) // ya anotado: el límite está puesto
	return orgLimitOf(out), nil
}

// tellOrgLimit cuenta el límite de la organización (who vacío: se quitó) en cada proyecto al que alcanza: los que se pueden
// escribir sin tener un rol en ellos. Los privados, archivados o cerrados no, que allí no cambia nada. El límite ya está puesto o
// quitado: si no se pueden leer los proyectos se anota y se devuelve el error, que solo mira quien puede reintentar.
func (s *Service) tellOrgLimit(ctx context.Context, orgID uuid.UUID, who string, until time.Time) error {
	if s.OnOrgLimit == nil {
		return nil
	}
	ctx = rls.WithOrg(context.WithoutCancel(ctx), orgID)
	projects, err := s.q.ListProjects(ctx, orgID)
	if err != nil {
		slog.WarnContext(ctx, "límite de organización: no se pudo avisar en sus proyectos", "organización", orgID, "error", err)
		return err
	}
	for _, p := range projects {
		if p.Visibility == authz.VisPrivate || p.ArchivedAt.Valid || p.QuarantinedAt.Valid || p.RestoreClosedAt.Valid {
			continue
		}
		s.OnOrgLimit(ctx, p, who, until)
	}
	return nil
}

// LiftOrgLimit quita el límite vigente de la organización antes de que venza. Dice si había alguno.
func (s *Service) LiftOrgLimit(ctx context.Context, orgID uuid.UUID, by store.User) (bool, error) {
	if by.Kind == "agent" {
		return false, userError{textos.ComunidadDominioLimitesQuitan}
	}
	n, err := s.q.LiftOrgInteractionLimits(ctx, store.LiftOrgInteractionLimitsParams{OrgID: orgID, LiftedBy: &by.ID})
	if err == nil && n > 0 {
		_ = s.tellOrgLimit(ctx, orgID, "", time.Time{}) // ya anotado: el límite está quitado
	}
	return n > 0, err
}

// ActiveOrgLimit es el límite vigente de la organización; ErrNotFound si no hay.
func (s *Service) ActiveOrgLimit(ctx context.Context, orgID uuid.UUID) (Limit, error) {
	r, err := s.q.ActiveOrgInteractionLimit(ctx, orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Limit{}, ErrNotFound
	}
	if err != nil {
		return Limit{}, err
	}
	return orgLimitOf(r), nil
}

// OrgLimitHistory son los últimos límites de la organización, el más reciente primero.
func (s *Service) OrgLimitHistory(ctx context.Context, orgID uuid.UUID, n int) ([]Limit, error) {
	rows, err := s.q.ListOrgInteractionLimits(ctx, store.ListOrgInteractionLimitsParams{OrgID: orgID, Limit: int32(n)})
	if err != nil {
		return nil, err
	}
	out := make([]Limit, len(rows))
	for i, r := range rows {
		out[i] = orgLimitOf(store.OrgInteractionLimit{ID: r.ID, OrgID: r.OrgID, Kind: r.Kind, NewDays: r.NewDays, Reason: r.Reason, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, LiftedAt: r.LiftedAt, LiftedBy: r.LiftedBy})
		out[i].By, out[i].LiftedBy = r.CreatedByHandle, r.LiftedByHandle
	}
	return out, nil
}
