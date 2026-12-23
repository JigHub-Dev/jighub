package api

// Lo que una zona protegida retiene no es un error (202 o 200 con `pending_approval`), pero tampoco entró: aquí se dice cuál es,
// quién la decide y cómo pasarlo a revisión. Lo usan escribir, revertir (uno y varios), llevar, aplicar sugerencias y unir.

import (
	"context"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// heldNext son las zonas que retuvieron la aprobación approval de ese tronco ("" es principal) y qué hacer con un envío.
func (a *API) heldNext(ctx context.Context, c caller, p store.Project, trunk, approval string) (zones []string, next string) {
	zones, said := a.heldBy(ctx, c, p, trunk, approval)
	return zones, said + " No repitas el envío: entra solo cuando la aprueben (GET …/approvals dice cómo va; en jh, «aprobacion ver»). " +
		"Para que antes se revise como propuesta, retírala (en Aprobaciones; un agente, POST …/approvals/" + approval + "/withdraw) " +
		"y sube el cambio como propuesta."
}

// heldMergeNext es heldNext para «unir»: ya es una propuesta, así que lo que cambia es cómo seguirla.
func (a *API) heldMergeNext(ctx context.Context, c caller, p store.Project, approval string) (zones []string, next string) {
	zones, said := a.heldBy(ctx, c, p, "", approval)
	return zones, said + " No vuelvas a unirla: entra sola cuando la aprueben (la propuesta lo lleva en `pending_approval`; " +
		"GET …/approvals dice cómo va; en jh, «aprobacion ver»). Para cambiar algo antes, retira la aprobación (en Aprobaciones; " +
		"un agente, POST …/approvals/" + approval + "/withdraw): la propuesta vuelve a quedar abierta."
}

// heldBy es lo común de los dos: qué lo retiene y quién lo decide. Las zonas solo se nombran a los miembros, como en la lista de
// aprobaciones; si no se pueden leer, se dice lo demás.
func (a *API) heldBy(ctx context.Context, c caller, p store.Project, trunk, approval string) (zones []string, said string) {
	if a.t.JD != nil && approval != "" && a.member(ctx, c, p) {
		if x, err := a.t.JD.Approval(jigd.WithTrunk(ctx, trunk), p.JigdProject, approval); err == nil {
			zones = x.Zones()
		}
	}
	what := "una zona protegida"
	if len(zones) > 0 {
		what = "una zona protegida («" + strings.Join(zones, "», «") + "»)"
	}
	return zones, "No ha entrado: " + what + " lo retiene (aprobación " + approval + "). La decide en la web, en Aprobaciones, una persona " +
		"con permiso de aprobar que no haya puesto nada en el cambio; un agente no puede."
}
