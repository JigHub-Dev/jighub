package jigd

import (
	"context"
	"time"
)

// uncutWait es lo más que dura, desde que se manda a jig una escritura, esperar su respuesta y anotar lo que conteste.
const uncutWait = 10 * time.Minute

// Uncut suelta ctx de la petición, con plazo propio: jig puede aplicar o retener una escritura aunque quien la pidió ya no esté,
// y si no se anota jighub no se entera. Conserva los valores de ctx (organización, identidad, tronco, memoria apartada).
func Uncut(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), uncutWait)
}
