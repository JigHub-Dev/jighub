package jigd

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// jig pone topes (por identidad, persona, IP y total) y contesta 429 `TooBusy` con `Retry-After`; por el socket contesta `Busy` sin
// plazo. jighub lee casi todo con una sola identidad, así que espera lo que jig pida y repite con el mismo `id`. Una escritura
// solo si jig asegura que no hizo nada o la reconoce por su `id` (repetiblePorID).
const (
	limitedTries = 4                      // intentos en total
	limitedWait  = 8 * time.Second        // lo más que se espera entre todos: la persona está delante de la página
	limitedPause = 500 * time.Millisecond // la primera pausa si jig no dice cuánto; las siguientes la doblan
	maxRetryWait = 5 * time.Minute        // lo más que se le cree a jig: un plazo enorme o equivocado dejaría un proyecto sin avisos
)

// retryAfter lee la cabecera en segundos o como fecha HTTP; 0 si no viene o no se entiende.
func retryAfter(h http.Header) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if s, err := strconv.ParseUint(v, 10, 32); err == nil {
		return time.Duration(s) * time.Second
	}
	if at, err := http.ParseTime(v); err == nil {
		return max(time.Until(at), 0)
	}
	return 0
}

// Limited dice si jig rechazó la petición por estar al tope u ocupado, y cuánto pide esperar (0 si no lo dice; como mucho
// maxRetryWait).
func Limited(err error) (time.Duration, bool) {
	var e *Error
	if !errors.As(err, &e) || e.Code != "Busy" && !e.Limited {
		return 0, false
	}
	return min(e.RetryAfter, maxRetryWait), true
}

// porPartes son las escrituras cuyo `Busy` del socket puede llegar con parte ya dentro: `git_push` entra un `land` por
// confirmación, y repetirlo con el mismo `base` después de que entraran algunas parece que el tronco avanzó por otro lado.
var porPartes = map[string]bool{"git_push": true}

// notApplied dice si consta que jig no hizo nada: su `TooBusy`, o el `Busy` del socket (salvo en porPartes). Un 429 sin eso es
// de un proxy.
func notApplied(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.NotApplied || e.Code == "Busy" && !e.Limited && !porPartes[e.Op])
}

// Jitter suma hasta un cuarto de d, para que quien espera lo mismo no vuelva a la vez.
func Jitter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	return d + rand.N(d/4+1)
}

// RetryPause cambia limitedPause en este cliente. Se llama antes de usarlo.
func (c *Client) RetryPause(d time.Duration) { c.pause = d }

// sendLimited es send esperando lo que jig pida cuando rechaza por el tope.
func (c *Client) sendLimited(ctx context.Context, op string, args map[string]any, out any) error {
	left := limitedWait
	pause := c.pause
	if pause <= 0 {
		pause = limitedPause
	}
	for try := 1; ; try++ {
		err := c.send(ctx, op, args, out)
		after, limited := Limited(err)
		if copiesBusy(err) { // una copia espera su turno en la cola de jighub, no en la petición
			return err
		}
		if !limited || sinEspera[op] || !readOnlyOps[op] && !repetiblePorID[op] && !notApplied(err) {
			return err
		}
		wait := after
		if wait <= 0 {
			wait, pause = pause, pause*2
		}
		wait = Jitter(wait)
		if try >= limitedTries || wait > left {
			slog.Warn("jig rechaza por el tope y no se reintenta más", "operación", op, "intentos", try, "espera pedida", after)
			return err
		}
		left -= wait
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
	}
}
