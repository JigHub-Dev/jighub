package vadmin

import (
	"context"
	"strings"

	"jighub/internal/salud"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// AdminAlertsVM es la página de avisos de la instalación.
type AdminAlertsVM struct {
	vbase.Page
	Alerts   []salud.Aviso
	Channels []string
	Failed   string // la clave cuyo cambio no se guardó
	Error    string // y por qué
}

// alertSummary dice en una línea cómo avisa una comprobación.
func alertSummary(ctx context.Context, a salud.Aviso) string {
	var by []string
	if a.Correo {
		to := textos.OrgAWhoAdmins.T(ctx)
		if len(a.Para) > 0 {
			to = strings.Join(a.Para, ", ")
		}
		by = append(by, textos.OrgAMailTo.T(ctx, to))
	}
	if a.Webhook {
		by = append(by, textos.OrgAWebhook.T(ctx))
	}
	out := textos.OrgANoAlert.T(ctx)
	if len(by) > 0 {
		out = strings.Join(by, textos.OrgAAnd.T(ctx))
	}
	if a.Hasta != nil {
		out += textos.OrgAAlertMuted.T(ctx, a.Hasta.Format("2006-01-02 15:04"))
	}
	return out
}
