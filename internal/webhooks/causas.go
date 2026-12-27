package webhooks

// Lo que entiende quien recibe: por qué no llegó (en su idioma), qué puede hacer y cuándo sale el siguiente intento.

import (
	"context"
	"crypto/x509"
	"errors"
	"strconv"
	"strings"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// tlsCause afina un fallo de certificado. El certificado es del destino, que ya pasó el filtro de direcciones: decir qué le
// pasa no revela nada de la instalación.
func tlsCause(err error) string {
	var issuer x509.UnknownAuthorityError
	var name x509.HostnameError
	var invalid x509.CertificateInvalidError
	switch {
	case errors.As(err, &name):
		return textos.WebhookCausaCertNombre.En(idioma.ES)
	case errors.As(err, &issuer):
		return textos.WebhookCausaCertEmisor.En(idioma.ES)
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return textos.WebhookCausaCertCaducado.En(idioma.ES)
	case strings.Contains(err.Error(), "HTTP response to HTTPS client"):
		return textos.WebhookCausaSinTLS.En(idioma.ES)
	}
	return errTLS
}

var fixedCauses = []idioma.Texto{
	textos.WebhookCausaDireccion, textos.WebhookCausaPlazo, textos.WebhookCausaTLS, textos.WebhookCausaCertCaducado,
	textos.WebhookCausaCertEmisor, textos.WebhookCausaCertNombre, textos.WebhookCausaSinTLS, textos.WebhookCausaConexion,
	textos.WebhookCausaCorte, textos.WebhookCausaOtra, textos.WebhookCausaPausado, textos.WebhookCausaColaLlena,
	textos.WebhookCausaSinAcceso, textos.WebhookCausaNombra, textos.EnjambreParteDestinoYaNoExiste,
	textos.EnjambreParteDireccionNoValida,
}

// Explain pone en el idioma de ctx la causa guardada de una entrega o de una pausa. Lo que no reconoce sale como está.
func Explain(ctx context.Context, stored string) string {
	for _, c := range fixedCauses {
		if stored == c.En(idioma.ES) {
			return c.T(ctx)
		}
	}
	if v, ok := strings.CutPrefix(stored, "respondió "); ok { // idioma: no
		if n, err := strconv.Atoi(v); err == nil {
			return textos.WebhookCausaRespondio.T(ctx, n)
		}
	}
	if v, ok := strings.CutPrefix(stored, "se llegó al tope de "); ok { // idioma: no
		num, rest, _ := strings.Cut(v, " ")
		_, when, found := strings.Cut(rest, "a partir del ") // idioma: no
		if n, err := strconv.Atoi(num); err == nil && found {
			return textos.WebhookCausaTope.T(ctx, n, strings.TrimSuffix(when, " (UTC)"))
		}
	}
	if num, rest, ok := strings.Cut(stored, " entregas seguidas fallaron."); ok { // idioma: no
		if n, err := strconv.Atoi(num); err == nil {
			head := textos.WebhookPausaFallos.T(ctx, n)
			if last, ok := strings.CutPrefix(rest, " La última: "); ok { // idioma: no
				return textos.WebhookPausaUltima.T(ctx, head, Explain(ctx, strings.TrimSuffix(last, ".")))
			}
			return head
		}
	}
	return stored
}

// pauseText es el motivo que se guarda al pausar por fallos, con la causa de la última entrega.
func pauseText(n int, last string) string {
	ctx := idioma.Con(context.Background(), "es")
	head := textos.WebhookPausaFallos.T(ctx, n)
	if last == "" {
		return head
	}
	return textos.WebhookPausaUltima.T(ctx, head, last)
}

// Advice dice qué puede hacer quien recibe ante una entrega que no llegó; vacío si no hay nada que aconsejar.
func (h Hook) Advice(ctx context.Context, d Delivery) string {
	if d.State == "delivered" || d.Error == "" {
		return ""
	}
	said := func(t idioma.Texto) bool { return d.Error == t.En(idioma.ES) }
	switch s := d.StatusCode; {
	case s == 400 || s == 401 || s == 403:
		if h.Format == "json" {
			return textos.WebhookPistaFirma.T(ctx, h.SecretHint)
		}
		return textos.WebhookPistaCredencial.T(ctx)
	case s == 404 || s == 405:
		return textos.WebhookPistaRuta.T(ctx)
	case s == 410:
		return textos.WebhookPistaYaNo.T(ctx)
	case s == 429:
		return textos.WebhookPistaCupo.T(ctx)
	case s >= 300 && s < 400:
		return textos.WebhookPistaRedirige.T(ctx)
	case s >= 500:
		return textos.WebhookPistaFalloSuyo.T(ctx)
	case said(textos.WebhookCausaPlazo):
		return textos.WebhookPistaPlazo.T(ctx)
	case said(textos.WebhookCausaDireccion):
		return textos.WebhookPistaNombre.T(ctx)
	case said(textos.WebhookCausaTLS), said(textos.WebhookCausaCertCaducado), said(textos.WebhookCausaCertEmisor),
		said(textos.WebhookCausaCertNombre), said(textos.WebhookCausaSinTLS):
		return textos.WebhookPistaCert.T(ctx)
	case said(textos.WebhookCausaConexion):
		return textos.WebhookPistaConexion.T(ctx)
	}
	return ""
}

// Retries dice, de una entrega pendiente, cuántos intentos quedan y no antes de cuándo sale el siguiente (nil: aún no se
// intentó), contando lo que haya pedido esperar el destino. left es 0 si no queda ninguno: ya terminó, o el webhook está apagado o en pausa y lo automático no saldrá.
func (h Hook) Retries(d Delivery) (left int, next *time.Time) {
	if d.State != "pending" || d.Attempts >= MaxAttempts {
		return 0, nil
	}
	if d.RedeliveryOf == nil && d.EventType != Ping && (!h.Active || h.Paused()) {
		return 0, nil
	}
	left = MaxAttempts - d.Attempts
	if d.Attempts > 0 && d.LastAttemptAt != nil {
		spent, wait := waited(d.waits, d.Attempts)
		t := d.LastAttemptAt.Add(wait)
		next = &t
		// Si el destino hizo esperar mucho, al plazo pueden no caberle todos.
		left = 1
		for n := d.Attempts + 1; n < MaxAttempts; n++ {
			if wait = nextWait(spent, n, MaxAttempts, 0); wait == 0 {
				break
			}
			spent += wait
			left++
		}
	}
	return left, next
}
