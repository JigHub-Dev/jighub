package jighub

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

// Mientras la instalación se actualiza o reinicia contesta 502 o 503, o corta la conexión. El cliente lo aguanta con esperas
// cortas y crecientes. Una escritura que el servidor pudo haber aplicado no se repite: solo si no se llegó a conectar, si la
// respuesta dice que no se hizo (`error.applied` = "no") o si es una creación con Idempotency-Key.

const (
	outageBudget = 30 * time.Second // lo que se espera, en total, a que vuelva
	firstPause   = time.Second      // la siguiente dobla, hasta maxPause
	maxPause     = 8 * time.Second
)

const (
	downText    = "el servidor no contesta (puede que se esté actualizando o reiniciando): vuelve a intentarlo en un momento"
	unknownText = "el servidor no contesta y no se sabe si la escritura se aplicó: compruébalo antes de repetirla"
)

// notSent dice que la petición no llegó a salir: no se pudo resolver el nombre, aceptar el certificado o conectar.
func notSent(err error) bool {
	var name *net.DNSError
	var cert *tls.CertificateVerificationError
	var op *net.OpError
	return errors.As(err, &name) || errors.As(err, &cert) || (errors.As(err, &op) && (op.Op == "dial" || op.Op == "proxyconnect"))
}

// likeRestart distingue una conexión negada o cortada de un nombre que no existe o de un plazo que venció.
func likeRestart(err error) bool {
	var name *net.DNSError
	var timeout net.Error
	return !errors.As(err, &name) && (!errors.As(err, &timeout) || !timeout.Timeout())
}

func isCertificate(err error) bool {
	var cert *tls.CertificateVerificationError
	return errors.As(err, &cert)
}

// outage lee lo que dice un 502 o un 503: applied («no»: consta que no se hizo) y stop (repetir no es seguro o no sirve).
func outage(data []byte) (applied string, stop bool) {
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Applied string `json:"applied"`
			Retry   *struct {
				Safe bool `json:"safe"`
			} `json:"retry"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &env) != nil {
		return "", false // un proxy
	}
	e := env.Error
	return e.Applied, (e.Retry != nil && !e.Retry.Safe) || e.Code == "disk_full" || e.Code == "installation_full"
}

// asked es el Retry-After de la respuesta; 0 si no vino.
func asked(h http.Header) time.Duration {
	if strings.TrimSpace(h.Get("Retry-After")) == "" {
		return 0
	}
	d, _ := retryAfter(h, 1)
	return d
}

// attempts es lo que se sabe de los envíos de una llamada.
type attempts struct {
	read, keyed  bool
	start, first time.Time
	waited       time.Duration
	pause        time.Duration
	odd          int   // repeticiones por un nombre o un plazo
	doubt        error // el primer envío que pudo aplicarse sin decirlo
}

// wait es cuánto esperar antes de repetir; false: ya no.
func (a *attempts) wait(ask, maxWait time.Duration) (time.Duration, bool) {
	if a.first.IsZero() {
		a.first, a.pause = time.Now(), firstPause
	}
	// Con clave, el tope cuenta desde el primer envío: el servidor guarda la clave de uno a medias un minuto por lo menos.
	since := a.first
	if a.keyed {
		since = a.start
	}
	left := outageBudget - max(a.waited, time.Since(since))
	if left < time.Second || ask > left || ask > maxWait || maxWait <= 0 {
		return 0, false
	}
	d := min(max(a.pause, ask), left, maxWait)
	a.pause = min(2*a.pause, maxPause)
	a.waited += d
	return d, true
}

// doubted es el error que se devuelve: tras un envío que pudo aplicarse, ese, salvo que lo último lo aclare.
func (a *attempts) doubted(status int, err error) error {
	if a.doubt != nil && a.keyed && (status == 0 || status == http.StatusUnauthorized || status == http.StatusTooManyRequests || status >= 500) {
		return a.doubt
	}
	return err
}

// explain dice en claro que no contesta, sin perder el error: errors.Is y errors.As lo siguen encontrando.
func explain(text string, err error) error { return fmt.Errorf("jighub: %s: %w", text, err) }
