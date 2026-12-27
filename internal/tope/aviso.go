package tope

// Cómo se dice que se llegó a un tope por tiempo: cuánto falta (Retry-After y la frase) y cada cuánto se cuenta. Un tope fijo,
// que no se libera solo, no pasa por aquí: no lleva Retry-After.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// RetryIn es cuánto falta, según err, para que vuelva a caber; 0 si no es un tope por tiempo. Lo dicen los errores que tienen
// el método RetryIn.
func RetryIn(err error) time.Duration {
	var t interface {
		error
		RetryIn() time.Duration
	}
	if !errors.As(err, &t) {
		return 0
	}
	return t.RetryIn()
}

// SetRetryAfter pone Retry-After en segundos enteros, hacia arriba. Con d <= 0 no pone nada.
func SetRetryAfter(h http.Header, d time.Duration) {
	if d > 0 {
		h.Set("Retry-After", strconv.FormatInt(int64((d+time.Second-1)/time.Second), 10))
	}
}

// Wait escribe una espera, hacia arriba: «40 s», «12 min», «3 h 5 min».
func Wait(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d s", max(int((d+time.Second-1)/time.Second), 1))
	}
	m := int((d + time.Minute - 1) / time.Minute)
	switch {
	case m < 60:
		return fmt.Sprintf("%d min", m)
	case m%60 == 0:
		return fmt.Sprintf("%d h", m/60)
	}
	return fmt.Sprintf("%d h %d min", m/60, m%60)
}

// Every escribe en español la ventana en la que cuenta un tope: «por minuto», «cada 10 minutos», «por hora», «cada 24 horas».
func Every(d time.Duration) string { return EveryIn(idioma.Con(context.Background(), "es"), d) }

// EveryIn es Every en el idioma de ctx.
func EveryIn(ctx context.Context, d time.Duration) string {
	switch {
	case d == time.Minute:
		return textos.EnjambreAgentesCadaMinuto.T(ctx)
	case d == time.Hour:
		return textos.EnjambreAgentesCadaHora.T(ctx)
	case d%time.Hour == 0:
		return textos.EnjambreAgentesCadaHoras.T(ctx, int(d/time.Hour))
	}
	return textos.EnjambreAgentesCadaMinutos.T(ctx, int(d/time.Minute))
}
