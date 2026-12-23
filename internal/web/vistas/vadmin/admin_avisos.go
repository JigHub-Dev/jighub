package vadmin

import (
	"jighub/internal/salud"
	"jighub/internal/web/vistas/vbase"
	"strings"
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
func alertSummary(a salud.Aviso) string {
	var by []string
	if a.Correo {
		to := "quien administra"
		if len(a.Para) > 0 {
			to = strings.Join(a.Para, ", ")
		}
		by = append(by, "correo a "+to)
	}
	if a.Webhook {
		by = append(by, "webhook")
	}
	out := "no avisa"
	if len(by) > 0 {
		out = strings.Join(by, " y ")
	}
	if a.Hasta != nil {
		out += ", silenciada hasta el " + a.Hasta.Format("2006-01-02 15:04") + " UTC"
	}
	return out
}
