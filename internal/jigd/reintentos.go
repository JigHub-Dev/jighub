package jigd

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"time"

	"jighub/internal/authz"
)

// jigd es uno solo y se reinicia al actualizarlo. En vez de enseñar el error, una llamada espera a que vuelva: una lectura se
// repite; una escritura, si consta que jigd no hizo nada (no hubo conexión, o dijo que se está parando) o si reconoce la repetida
// por su `id` (repetiblePorID). Las demás no: no se sabe si la que se cortó llegó a aplicarse (docs/PETICIONES-A-JIG.md). Lo que sube contenido
// sin entrarlo (nadaEntra) no deja esa duda.

// repetiblePorID son las escrituras que se pueden volver a enviar aunque la primera saliera: jigd comprueba el estado y contesta lo
// de la primera vez para un mismo `id` (land, graft, revert, blob_put, project_create), o repetirla no cambia
// nada (project_access, project_group, blob_missing).
var repetiblePorID = map[string]bool{"land": true, "graft": true, "revert": true, "blob_missing": true, "blob_put": true, "project_create": true, "project_access": true, "project_group": true}

// DefaultWait es lo más que el servidor espera a que jigd vuelva (WaitFor).
const DefaultWait = 15 * time.Second

// WaitFor hace que las llamadas esperen hasta d a un jigd que se reinicia; sin llamarlo fallan al momento. Si jigd lleva más que
// eso sin contestar no está reiniciando: las llamadas siguientes fallan al momento hasta que una salga bien. Se fija antes de usar
// el cliente.
func (c *Client) WaitFor(d time.Duration) { c.wait = d }

// sinEspera son las operaciones que no se repiten: las sondas tienen que decir la verdad de ahora, y quien sigue el diario de
// eventos ya reintenta por su cuenta; `code_search` tiene plazo propio y quien busca puede volver a pedirlo.
var sinEspera = map[string]bool{"ping": true, "events": true, "code_search": true}

// Is hace que el 502/503/504 de un proxy delante de jigd cuente como que jigd no responde, y que «no queda sitio en el disco»,
// dicho por jig o por la puerta de aquí (puerta.go), sea el mismo authz.ErrDiskFull que mira el resto.
func (e *Error) Is(target error) bool {
	switch target {
	case ErrUnavailable:
		return e.Code == "Unavailable"
	case authz.ErrDiskFull:
		return e.Code == "DiskFull" || e.Reason() == "disk_full"
	}
	return false
}

// falloConexion es ErrUnavailable sabiendo qué pasó con la petición.
type falloConexion struct {
	err       error
	sinEnviar bool // no hubo conexión: la petición no llegó a salir
}

func (f *falloConexion) Error() string { return ErrUnavailable.Error() + ": " + f.err.Error() }

// Unwrap deja que errors.Is(err, ErrUnavailable) lo reconozca.
func (f *falloConexion) Unwrap() error { return ErrUnavailable }

// NeverSent dice que ningún intento llegó a jig (no hubo conexión) o que los que llegaron los rechazó por estar parándose: no hizo
// ni apartó nada.
func NeverSent(err error) bool {
	return !MaybeDone(err) && sinHacer(err)
}

// sinHacer dice si consta que jig no hizo nada con ese intento. El que se está parando contesta eso antes de mirar la petición.
func sinHacer(err error) bool {
	var f *falloConexion
	var e *Error
	return errors.As(err, &f) && f.sinEnviar || errors.As(err, &e) && !e.NotJig && e.Reason() == ReasonShuttingDown
}

// sinRespuesta envuelve un fallo de transporte.
func sinRespuesta(err error) error {
	var op *net.OpError
	return &falloConexion{err: err, sinEnviar: errors.As(err, &op) && op.Op == "dial"}
}

// quizaHecha envuelve el fallo de una escritura que salió hacia jig y se quedó sin respuesta: puede haberse aplicado.
type quizaHecha struct{ error }

func (q quizaHecha) Unwrap() error { return q.error }

// nadaEntra son las escrituras que no tocan ningún tronco (lo que sube `blob_put` espera a que un `land` lo nombre): cortadas a
// medias, no cuentan como quizá hechas.
var nadaEntra = map[string]bool{"blob_missing": true, "blob_put": true}

func quiza(op string, err error) error {
	if !writeOps[op] || nadaEntra[op] || !errors.Is(err, ErrUnavailable) {
		return err
	}
	if sinHacer(err) {
		return err
	}
	return quizaHecha{err}
}

// MaybeDone dice que err no permite afirmar que la escritura no se hizo: no hay que contarlo como un fallo seguro.
func MaybeDone(err error) bool {
	var q quizaHecha
	return errors.As(err, &q)
}

// repetible dice si tiene sentido volver a enviar la operación tras ese fallo.
func repetible(op string, err error) bool {
	if sinEspera[op] || !errors.Is(err, ErrUnavailable) {
		return false
	}
	if sinHacer(err) {
		return true
	}
	var f *falloConexion
	if !errors.As(err, &f) { // 502/503/504 de un proxy: no se sabe si llegó
		return readOnlyOps[op] || repetiblePorID[op]
	}
	var ne net.Error
	if errors.As(f.err, &ne) && ne.Timeout() { // jigd está, pero tarda: repetir solo lo alarga
		return false
	}
	return readOnlyOps[op] || repetiblePorID[op]
}

// sendWaiting es send esperando a que jigd vuelva si se está reiniciando.
func (c *Client) sendWaiting(ctx context.Context, op string, args map[string]any, out any) error {
	limite := time.Now().Add(c.wait)
	ctx = WithRequestID(ctx, c.requestID(ctx)) // el mismo `id` en todos los intentos
	pausa := 100 * time.Millisecond
	dudosa := false // algún intento pudo aplicarse
	for intento := 1; ; intento++ {
		err := c.sendLimited(ctx, op, args, out)
		dudosa = dudosa || MaybeDone(err)
		if !errors.Is(err, ErrUnavailable) {
			c.downSince.Store(0) // jigd contestó (aunque fuera con un error suyo)
			return err
		}
		if errors.Is(ctx.Err(), context.Canceled) { // quien pedía se fue: no dice nada de jigd
			if dudosa && !MaybeDone(err) {
				return quizaHecha{err}
			}
			return err
		}
		ahora := time.Now()
		c.downSince.CompareAndSwap(0, ahora.UnixNano())
		caidoDesde := time.Unix(0, c.downSince.Load())
		if dudosa && !MaybeDone(err) {
			err = quizaHecha{err}
		}
		if !repetible(op, err) || ahora.Sub(caidoDesde) >= c.wait || ahora.Add(pausa).After(limite) || ctx.Err() != nil {
			return err
		}
		if intento == 1 {
			slog.Info("jigd no responde; se espera a que vuelva", "operación", op, "error", err)
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(pausa):
		}
		pausa = min(pausa*2, time.Second)
	}
}
