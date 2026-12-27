package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/idioma"
	"jighub/internal/salud"
	"jighub/internal/textos"
)

// diagnosticoAlertas dice en el informe de soporte qué comprobaciones no avisan como de fábrica: explica un aviso que no
// llegó. Sin nombres: de los destinatarios, solo cuántos.
func diagnosticoAlertas(ctx context.Context, pool *pgxpool.Pool, w io.Writer) {
	list, err := salud.Avisos(ctx, pool, time.Now())
	if err != nil {
		fmt.Fprintln(w, textos.DiagSaludNoMiro.T(ctx, idioma.Mensaje(ctx, err)))
		return
	}
	for _, a := range list {
		if a.Correo && a.Webhook && a.Hasta == nil && len(a.Para) == 0 {
			continue
		}
		muted := textos.DiagNo.T(ctx)
		if a.Hasta != nil {
			muted = textos.DiagSaludHasta.T(ctx, a.Hasta.Format(time.DateTime))
		}
		siONo := func(b bool) string {
			if b {
				return textos.DiagSi.T(ctx)
			}
			return textos.DiagNo.T(ctx)
		}
		fmt.Fprintln(w, textos.DiagSaludLinea.T(ctx, a.Clave, siONo(a.Correo), siONo(a.Webhook))+textos.DiagSaludPara.T(ctx, len(a.Para))+
			textos.DiagSaludSilenciada.T(ctx, muted))
	}
}
