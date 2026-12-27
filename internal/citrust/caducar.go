package citrust

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Una sola regla, sin enumerar caminos: una política deja de valer en cuanto quien responde por ella no puede lo que hizo falta
// para crearla (rol de organización, de proyecto o de equipo, administración de la instalación, exigencias de la organización) y
// lo recuerda: queda caducada aunque le devuelvan el permiso, hasta que alguien la confirme. Se comprueba al canjear, al
// listarlas y en el barrido de cada minuto (internal/jobs).

// CreatorStands dice si quien responde por pol todavía puede. Un error es de la base: nunca se toma como que no.
func CreatorStands(ctx context.Context, q store.Querier, az *authz.Authorizer, pol store.TrustPolicy) (bool, error) {
	if pol.CreatedBy == nil {
		return false, nil
	}
	// Si la política sigue valiendo no depende de por dónde llega la petición que lo pregunta.
	ctx = authz.WithoutOrigin(authz.WithoutSession(ctx))
	u, err := q.GetUser(ctx, *pol.CreatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil || u.DisabledAt.Valid || u.Kind == "agent" {
		return false, err
	}
	agent, err := q.GetUser(ctx, pol.AgentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	by := authz.ActorOf(u)
	d, err := az.Decide(ctx, by, authz.AgentManage, authz.AgentRes(agent))
	if err != nil || !d.Allowed {
		return false, err
	}
	if pol.ProjectID == nil {
		d, err = az.Decide(ctx, by, authz.OrgSettings, authz.OrgRes(pol.OrgID))
		return err == nil && d.Allowed, err
	}
	p, err := q.GetProjectByID(ctx, *pol.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	d, err = az.Decide(ctx, by, authz.ProjectSettings, authz.ProjectRes(p))
	return err == nil && d.Allowed, err
}

// Expire caduca pol si quien responde por ella ya no puede, y lo dice.
func Expire(ctx context.Context, q store.Querier, az *authz.Authorizer, pol store.TrustPolicy) (bool, error) {
	ok, err := CreatorStands(ctx, q, az, pol)
	if err != nil || ok || pol.CreatedBy == nil {
		return false, err
	}
	n, err := q.ExpireTrustPolicy(ctx, store.ExpireTrustPolicyParams{ID: pol.ID, CreatedBy: *pol.CreatedBy})
	if err != nil || n == 0 {
		return false, err
	}
	return true, audit.Record(ctx, q, audit.Event{OrgID: &pol.OrgID, Action: audit.CITrustExpired, ResourceKind: "trust_policy", ResourceID: pol.ID.String(),
		Detail: map[string]any{"nombre": pol.Name, "motivo": "quien respondía por ella ya no puede"}}) // idioma: no (queda guardado en la auditoría)
}

// ExpireStale repasa las vigentes de una organización (nil: de todas; q tiene que verlas) y caduca las que ya no valen.
func ExpireStale(ctx context.Context, q store.Querier, az *authz.Authorizer, org *uuid.UUID) (int, error) {
	pols, err := q.ListCurrentTrustPolicies(ctx, org)
	if err != nil {
		return 0, err
	}
	n := 0
	var failed error
	for _, p := range pols {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		done, err := Expire(ctx, q, az, p)
		if err != nil {
			failed = errors.Join(failed, err) // una que falla no deja las demás sin repasar
		}
		if done {
			n++
		}
	}
	return n, failed
}
