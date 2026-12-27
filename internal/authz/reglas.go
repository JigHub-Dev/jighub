package authz

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"jighub/internal/db"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Tope de días de las credenciales: el de las reglas de una organización y el que endurece un proyecto
// (docs/diseno/reglas-de-organizacion.md). Una credencial más larga no sirve en esa organización o en ese proyecto; en los
// demás sigue como estaba. Vale para todo lo que pasa por Decide y por las listas, también para el token hacia jigd.
//
// Lo emitido antes de que el tope rigiera no se corta de golpe: un token de fecha fija vale hasta su fecha, y un permiso que se
// renueva solo (aplicaciones y máquinas) tiene los días del tope contados desde que rige. Quien administra puede quitar ese
// plazo («Revocar»): lo anterior a esa hora que no cumplía el tope de entonces deja de servir.

// TokenTooLongReason es la negativa por el tope de días.
const TokenTooLongReason = "la organización o el proyecto admiten credenciales de menos días que esta: emite un token más corto o vuelve a iniciar la sesión" // idioma: no, motivo que comparan los programas e interno

func (t *TokenScope) dated() bool { return t != nil && !t.Born.IsZero() }

// dayRule es un tope de días: rige desde Since; lo anterior a Cut se mide contra CutDays sin plazo de gracia.
type dayRule struct {
	Days, CutDays int32
	Since, Cut    time.Time
}

// allows dice si una credencial nacida en born vale bajo la regla. expires cero es un permiso que se renueva solo.
func (r dayRule) allows(born, expires, now time.Time) bool {
	if born.Before(r.Cut) && !fitsDays(born, expires, time.Time{}, r.CutDays, now) {
		return false
	}
	return fitsDays(born, expires, r.Since, r.Days, now)
}

// fitsDays es la cuenta de un solo tope.
func fitsDays(born, expires, since time.Time, days int32, now time.Time) bool {
	most := time.Duration(days) * 24 * time.Hour
	if !expires.IsZero() {
		// El vencimiento se calcula un momento después de que la base ponga created_at.
		return born.Before(since) || expires.Sub(born) <= most+time.Minute
	}
	start := born
	if since.After(start) {
		start = since
	}
	return now.Before(start.Add(most))
}

// outOfDays dice a qué deja fuera el tope de días: a la organización entera (whole) o a algunos de esos proyectos suyos.
func (a *Authorizer) outOfDays(ctx context.Context, t *TokenScope, org uuid.UUID, projects []uuid.UUID) (whole bool, out map[uuid.UUID]bool, err error) {
	if !t.dated() || org == uuid.Nil {
		return false, nil, nil
	}
	var rows []store.ListTokenDayRulesRow
	read := func(ctx context.Context) (err error) {
		rows, err = a.q.ListTokenDayRules(ctx, store.ListTokenDayRulesParams{OrgID: org, Projects: projects})
		return err
	}
	if rls.From(ctx).Covers(rls.Scope{Org: org}) {
		err = read(ctx)
	} else {
		err = db.Seeing(ctx, org, "authz: tope de días de las credenciales", read) // idioma: no, motivo que comparan los programas e interno
	}
	if err != nil {
		return false, nil, err
	}
	now := time.Now()
	for _, r := range rows {
		if r.MaxTokenDays == nil {
			continue
		}
		rule := dayRule{Days: *r.MaxTokenDays, Since: r.TokensSince.Time, Cut: r.TokensCutAt.Time}
		if r.TokensCutDays != nil {
			rule.CutDays = *r.TokensCutDays
		}
		if rule.allows(t.Born, t.Expires, now) {
			continue
		}
		if r.RuleID == org {
			whole = true
			continue
		}
		if out == nil {
			out = map[uuid.UUID]bool{}
		}
		out[r.RuleID] = true
	}
	return whole, out, nil
}

// withinDays deja de rows lo que la credencial alcanza según los topes de días.
func (a *Authorizer) withinDays(ctx context.Context, t *TokenScope, rows []store.Project) ([]store.Project, error) {
	if !t.dated() || len(rows) == 0 {
		return rows, nil
	}
	byOrg := map[uuid.UUID][]uuid.UUID{}
	for _, p := range rows {
		byOrg[p.OrgID] = append(byOrg[p.OrgID], p.ID)
	}
	a.juntarDias(ctx, t, byOrg)
	gone := map[uuid.UUID]bool{}
	for org, ids := range byOrg {
		whole, out, err := a.outOfDays(ctx, t, org, ids)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if whole || out[id] {
				gone[id] = true
			}
		}
	}
	if len(gone) == 0 {
		return rows, nil
	}
	return slices.DeleteFunc(slices.Clone(rows), func(p store.Project) bool { return gone[p.ID] }), nil
}
