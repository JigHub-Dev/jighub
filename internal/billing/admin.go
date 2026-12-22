package billing

// El plan sin cobro: el que asigna la administración de la instalación y la retirada de los que se consiguieron sin pagar.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// providerAdmin marca en org_subscriptions.provider un plan que puso la administración.
const providerAdmin = "admin"

// AdminPlan lee el plan de cualquier organización y los que se le pueden asignar, incluidos los que no se ofrecen. Solo la
// administración de la instalación.
func (s *Service) AdminPlan(ctx context.Context, c accounts.Caller, org store.Organization) (sum quota.Limits, plans []store.Plan, err error) {
	if !s.az.Can(ctx, c.Actor, authz.InstanceRead, authz.Resource{}) {
		return sum, nil, s.mustAdmin(ctx, c, org)
	}
	err = s.tx(ctx, org.ID, func(q *store.Queries) (err error) {
		if sum, err = s.quota.Limits(ctx, q, org.ID); err != nil {
			return err
		}
		plans, err = q.ListPlans(ctx)
		return err
	})
	return sum, plans, err
}

// AdminSetPlan pone a una organización en un plan, sin cobro ni vencimiento. Solo la administración de la instalación; la web
// pide antes «confirma que eres tú». Si el plan permite menos de lo que ya se usa, nada se borra.
func (s *Service) AdminSetPlan(ctx context.Context, c accounts.Caller, org store.Organization, planKey string) (store.Plan, error) {
	var plan store.Plan
	if !s.az.Can(ctx, c.Actor, authz.InstanceRead, authz.Resource{}) {
		return plan, s.mustAdmin(ctx, c, org)
	}
	if err := requireCloud(s); err != nil {
		return plan, err
	}
	err := s.tx(ctx, org.ID, func(q *store.Queries) error {
		sub, err := s.locked(ctx, q, org.ID)
		if err != nil {
			return err
		}
		plan, err = q.GetPlan(ctx, planKey)
		if errors.Is(err, pgx.ErrNoRows) {
			return invalid("Ese plan no existe.")
		} else if err != nil {
			return err
		}
		if err := q.AssignOrgPlan(ctx, store.AssignOrgPlanParams{OrgID: org.ID, PlanKey: plan.Key,
			CurrentPeriodStart: pgtype.Timestamptz{Time: s.Now(), Valid: true}, Provider: providerAdmin}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.BillingPlanChanged, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"de": sub.PlanKey, "a": plan.Key, "por": "administración"}}.By(c.Actor))
	})
	return plan, err
}

// RevokeUnpaid pasa a Gratis las organizaciones de la nube con un plan de pago conseguido sin pagar (proveedor de pruebas). No
// borra nada: proyectos, miembros, facturas de prueba y límites a mano siguen, y cada retirada queda en el registro y en la
// auditoría de la organización. Sin planes (single) o con un proveedor que cobra no hace nada. Devuelve cuántas cambió.
func (s *Service) RevokeUnpaid(ctx context.Context) (int, error) {
	if !s.Enabled() || s.prov.Charges() {
		return 0, nil
	}
	orgs, err := s.q.ListUnpaidPlanOrgs(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	var failed []error
	for _, id := range orgs {
		changed, err := s.revoke(ctx, id)
		if err != nil {
			failed = append(failed, fmt.Errorf("retirando el plan de %s: %w", id, err))
			continue
		}
		if changed {
			n++
		}
	}
	return n, errors.Join(failed...)
}

func (s *Service) revoke(ctx context.Context, id uuid.UUID) (changed bool, err error) {
	var slug, prev string
	err = s.tx(ctx, id, func(q *store.Queries) error {
		sub, err := q.LockOrgSubscription(ctx, id)
		if err != nil {
			return err
		}
		plan, err := q.GetPlan(ctx, sub.PlanKey)
		if err != nil || plan.MonthlyCents == 0 || sub.Provider != s.prov.Name() { // otro proceso llegó antes
			return err
		}
		org, err := q.GetOrg(ctx, id)
		if err != nil {
			return err
		}
		if err := q.AssignOrgPlan(ctx, store.AssignOrgPlanParams{OrgID: id, PlanKey: quota.PlanFree,
			CurrentPeriodStart: pgtype.Timestamptz{Time: s.Now(), Valid: true}, Provider: sub.Provider}); err != nil {
			return err
		}
		changed, slug, prev = true, org.Slug, plan.Key
		return audit.Write(ctx, q, audit.Event{OrgID: &id, ActorKind: "system", Action: audit.BillingPlanChanged, ResourceKind: "org", ResourceID: org.Slug,
			Detail: map[string]any{"de": plan.Key, "a": quota.PlanFree, "motivo": "plan de pago conseguido sin pagar"}})
	})
	if err == nil && changed {
		slog.Warn("facturación: la organización tenía un plan de pago sin cobro y pasó a Gratis; no se borró nada", "org", slug, "plan_anterior", prev)
	}
	return changed, err
}
