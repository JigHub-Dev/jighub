package jighub

import (
	"errors"
	"fmt"
	"net/http"
	"time"
)

// Error es una respuesta de error de la API: `{"error": {"code", "message", "request_id"}}` más el estado HTTP.
type Error struct {
	Status     int           // estado HTTP
	Code       string        // código estable de la API (`not_found`, `rate_limited`, `invalid_cursor`…); vacío si la respuesta no era de la API
	Message    string        // explicación legible
	RequestID  string        // el mismo valor que la cabecera X-Request-Id; dalo al pedir ayuda
	Details    any           // datos extra de algunos errores (por ejemplo qué campos fallaron)
	RetryAfter time.Duration // en un 429, un 502 o un 503, lo que pidió esperar el servidor
}

func (e *Error) Error() string {
	s := fmt.Sprintf("jighub: %d", e.Status)
	if e.Code != "" {
		s += " " + e.Code
	}
	if e.Message != "" {
		s += ": " + e.Message
	}
	if e.RequestID != "" {
		s += " (request_id " + e.RequestID + ")"
	}
	return s
}

// ErrNotModified lo devuelven las lecturas que llevaron WithIfNoneMatch cuando el servidor contesta 304: lo guardado sigue valiendo.
var ErrNotModified = errors.New("jighub: 304 sin cambios")

// IsNotFound dice si el error es un 404 (que también es lo que se ve de un proyecto privado sin acceso).
func IsNotFound(err error) bool { return hasStatus(err, http.StatusNotFound) }

// IsUnauthorized dice si el error es un 401: falta el token o no vale.
func IsUnauthorized(err error) bool { return hasStatus(err, http.StatusUnauthorized) }

// IsForbidden dice si el error es un 403: el token no permite esto.
func IsForbidden(err error) bool { return hasStatus(err, http.StatusForbidden) }

// IsRateLimited dice si el error es un 429 que ya agotó los reintentos.
func IsRateLimited(err error) bool { return hasStatus(err, http.StatusTooManyRequests) }

func hasStatus(err error, status int) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == status
}
