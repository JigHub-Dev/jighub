package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/salud"
)

// diagnosticoAlertas dice en el informe de soporte qué comprobaciones no avisan como de fábrica: explica un aviso que no
// llegó. Sin nombres: de los destinatarios, solo cuántos.
func diagnosticoAlertas(ctx context.Context, pool *pgxpool.Pool, w io.Writer) {
	list, err := salud.Avisos(ctx, pool, time.Now())
	if err != nil {
		fmt.Fprintf(w, "Avisos de salud: no se pudo mirar: %v\n", err)
		return
	}
	for _, a := range list {
		if a.Correo && a.Webhook && a.Hasta == nil && len(a.Para) == 0 {
			continue
		}
		muted := "no"
		if a.Hasta != nil {
			muted = "hasta " + a.Hasta.Format(time.DateTime)
		}
		fmt.Fprintf(w, "Aviso de salud «%s»: correo %s, webhook %s, destinatarios elegidos %d, silenciada %s\n", a.Clave, siNo(a.Correo), siNo(a.Webhook), len(a.Para), muted)
	}
}
