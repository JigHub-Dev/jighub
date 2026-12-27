package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/textproto"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/secretos"
	"jighub/internal/store"
)

// Rebotes en la respuesta SMTP. Un rechazo definitivo de la dirección no se reintenta. Cualquier otro se reintenta con espera que
// se dobla (de un minuto a seis horas) y, tras maxIntentos seguidos, se abandona el envío. Se cuenta por dirección en la base
// (mail_retries). Los códigos de acceso se intentan siempre. Lo que el proveedor rechaza después de aceptar el mensaje no llega
// aquí: haría falta recibir sus avisos.

var (
	// ErrRechazada es una dirección que el servidor rechaza para siempre.
	ErrRechazada = errors.New("notify: el servidor rechaza la dirección") // idioma: no (va al registro)
	// ErrAgotada es un envío que se abandona tras fallar maxIntentos veces seguidas.
	ErrAgotada = errors.New("notify: la dirección sigue fallando; se abandona el envío") // idioma: no (va al registro)
	// ErrEspera es una dirección que falló hace poco: el envío queda pendiente.
	ErrEspera   = errors.New("notify: la dirección falló hace poco; el envío espera") // idioma: no (va al registro)
	errPasajero = errors.New("notify: el servidor no admite el envío por ahora")      // idioma: no (va al registro)
)

const maxIntentos = 10

// Definitivo dice si un envío no hay que volver a intentarlo.
func Definitivo(err error) bool { return errors.Is(err, ErrRechazada) || errors.Is(err, ErrAgotada) }

// rechazoDestino clasifica la respuesta a RCPT. Solo es definitivo el rechazo de la dirección: un 5.7.x es una política del
// servidor (relé, reputación) y un 5.2.2 un buzón lleno, que se vacía; como los demás, se reintentan con final.
func rechazoDestino(err error) error {
	var p *textproto.Error
	if errors.As(err, &p) && (p.Code == 550 || p.Code == 551 || p.Code == 553) &&
		!strings.HasPrefix(p.Msg, "5.7.") && !strings.HasPrefix(p.Msg, "5.2.2") {
		return fmt.Errorf("%w: %w", ErrRechazada, err)
	}
	return rechazoMensaje(err)
}

// rechazoMensaje clasifica una negativa que no es de la dirección, al destinatario o al mensaje: se reintenta con final. Un
// fallo de red no dice nada de la dirección y no cuenta.
func rechazoMensaje(err error) error {
	var p *textproto.Error
	if errors.As(err, &p) {
		return fmt.Errorf("%w: %w", errPasajero, err)
	}
	return err
}

func esDeAcceso(class Class) bool {
	return class == ClassCode || class == ClassCodeFirst || class == ClassSignup
}

// enEspera da ErrRechazada si la dirección está suprimida y ErrEspera si todavía no le toca otro intento. A los códigos de
// acceso no los frena ninguna de las dos.
func (m *Mailer) enEspera(ctx context.Context, class Class, to string) error {
	if esDeAcceso(class) {
		return nil
	}
	switch gone, err := m.Q.IsMailSuppressed(ctx, strings.ToLower(to)); {
	case err != nil:
		return fmt.Errorf("notify: direcciones suprimidas: %w", err) // idioma: no (va al registro)
	case gone:
		return fmt.Errorf("%w: está suprimida", ErrRechazada) // idioma: no (va al registro)
	}
	r, err := m.Q.GetMailRetry(ctx, strings.ToLower(to))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("notify: reintentos de correo: %w", err) // idioma: no (va al registro)
	case r.NextTry.Time.After(m.now()):
		return ErrEspera
	}
	return nil
}

// transmit entrega el mensaje al servidor, suprime la dirección que rechaza para siempre y lleva la cuenta de sus fallos
// pasajeros. Si el servidor acepta una suprimida (un código de acceso o una confirmación pedida), deja de estarlo.
func (m *Mailer) transmit(ctx context.Context, class Class, to, subject, body, unsubscribe, hilo string) error {
	// Todo correo pasa por aquí (o por DeliverWithoutDatabase): ninguno lleva un secreto de jighub.
	err := m.Transport(to, secretos.TaparPropios(subject), secretos.TaparPropios(body), unsubscribe, hilo)
	m.anotarSalida(err)
	mark, cancel := anotar(ctx)
	defer cancel()
	address := strings.ToLower(to)
	if errors.Is(err, ErrRechazada) {
		if serr := m.Q.SuppressMail(mark, address); serr != nil {
			slog.Warn("correo: no se pudo suprimir la dirección", "error", serr)
		}
	}
	if err == nil {
		if serr := m.Q.UnsuppressMail(mark, address); serr != nil {
			slog.Warn("correo: no se pudo quitar la supresión", "error", serr)
		}
	}
	if esDeAcceso(class) {
		return err
	}
	switch {
	case err == nil:
		if derr := m.Q.DeleteMailRetry(mark, address); derr != nil {
			slog.Warn("correo: no se pudo borrar la cuenta de reintentos", "error", derr)
		}
	case errors.Is(err, errPasajero):
		n, berr := m.Q.BumpMailRetry(mark, store.BumpMailRetryParams{Address: address, Now: pgtype.Timestamptz{Time: m.now(), Valid: true}})
		if berr != nil {
			slog.Warn("correo: no se pudo anotar el reintento", "error", berr)
		} else if n >= maxIntentos {
			return fmt.Errorf("%w: %w", ErrAgotada, err)
		}
	}
	return err
}

// tratado dice si un envío ya no hay que volver a intentarlo: salió, o la dirección lo rechaza. Lo demás queda pendiente.
func tratado(err error, handle string) bool {
	switch {
	case err == nil:
		return true
	case Definitivo(err):
		slog.Warn("correo: no se volverá a intentar", "usuario", handle, "error", err)
		return true
	case errors.Is(err, ErrDailyLimit), errors.Is(err, ErrEspera):
	default:
		slog.Error("correo: no se pudo enviar", "usuario", handle, "error", err)
	}
	return false
}
