package vbase

import (
	"context"
	"jighub/internal/auth"
	"jighub/internal/web/ui"
	"strconv"
)

type CtxLoginAlerts struct{}

// loginBanner arma el banner del shell a partir de los avisos del contexto; nil si no hay.
func loginBanner(ctx context.Context) *ui.Banner {
	alerts, _ := ctx.Value(CtxLoginAlerts{}).([]auth.LoginAlert)
	if len(alerts) == 0 {
		return nil
	}
	a := alerts[0]
	text := "Se entró a tu cuenta desde un dispositivo nuevo: " + a.Device + ", " + ui.Rel(a.Created) + "."
	if len(alerts) > 1 {
		text = strconv.Itoa(len(alerts)) + " accesos nuevos a tu cuenta; el último desde " + a.Device + ", " + ui.Rel(a.Created) + "."
	}
	return &ui.Banner{Kind: "aviso", Text: text + " ¿Fuiste tú?", Href: "/ajustes/sesiones", Link: "Revisar sesiones"}
}
