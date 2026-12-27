package vbase

import (
	"context"
	"time"

	"jighub/internal/auth"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
)

type CtxLoginAlerts struct{}

// loginBanner arma el banner del shell a partir de los avisos del contexto; nil si no hay.
func loginBanner(ctx context.Context) *ui.Banner {
	alerts, _ := ctx.Value(CtxLoginAlerts{}).([]auth.LoginAlert)
	if len(alerts) == 0 {
		return nil
	}
	a := alerts[0]
	device := auth.DeviceLabelIn(ctx, a.Device)
	text := textos.CuentasEntrarAccesoNuevo.T(ctx, device, RelIn(ctx, a.Created))
	if len(alerts) > 1 {
		text = textos.CuentasEntrarAccesosNuevos.T(ctx, idioma.Numero(ctx, len(alerts)), device, RelIn(ctx, a.Created))
	}
	return &ui.Banner{Kind: "aviso", Text: text, Href: "/ajustes/sesiones", Link: textos.CuentasEntrarRevisarSesion.T(ctx)}
}

// RelIn es ui.Rel en el idioma de ctx.
func RelIn(ctx context.Context, t time.Time) string {
	if idioma.Actual(ctx) == idioma.ES || t.IsZero() {
		return ui.Rel(t)
	}
	d := ui.Ahora().Sub(t)
	switch {
	case d < 0:
		return textos.CuentasEntrarYaMismo.T(ctx)
	case d < time.Minute:
		return textos.CuentasEntrarHaceUnMomento.T(ctx)
	case d < time.Hour:
		return textos.CuentasEntrarHaceMin.T(ctx, idioma.Numero(ctx, int(d.Minutes())))
	case d < 24*time.Hour:
		return textos.CuentasEntrarHaceH.T(ctx, idioma.Numero(ctx, int(d.Hours())))
	case d < 48*time.Hour:
		return textos.CuentasEntrarAyer.T(ctx)
	case d < 30*24*time.Hour:
		return textos.CuentasEntrarHaceD.T(ctx, idioma.Numero(ctx, int(d.Hours()/24)))
	}
	return idioma.Dia(ctx, t.Local())
}
