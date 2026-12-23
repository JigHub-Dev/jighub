package packages

import (
	"errors"
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/quota"
	"jighub/internal/tope"
)

// shrink es qué hacer cuando lo que se sube no cabe.
const shrink = "Quita del paquete lo que no haga falta («files» en package.json o .npmignore; `npm pack --dry-run` enseña qué va) o parte el archivo."

// TooLargeMsg es lo que se contesta a una publicación que no cabe: qué hacer y los topes.
func TooLargeMsg() string { return "La publicación es demasiado grande. " + shrink + " " + Limits() }

// Classify dice cómo se contesta un fallo: estado HTTP, código estable y texto para la persona. Un fallo que no es de quien
// pide sale como 500 sin detalles.
func Classify(err error) (status int, code, msg string) {
	var (
		own  *Error
		full *quota.Exceeded
		big  *http.MaxBytesError
		mem  *tope.MemoryError
	)
	switch {
	case errors.As(err, &own):
		return own.Status, codeOf(own), own.Msg
	case errors.As(err, &full):
		return http.StatusRequestEntityTooLarge, "quota", full.Error()
	case errors.As(err, &big):
		if big.Limit < 1<<20 { // una petición pequeña (una etiqueta), no una publicación
			return http.StatusRequestEntityTooLarge, "too_large", "La subida pasa del tope."
		}
		return http.StatusRequestEntityTooLarge, "too_large", TooLargeMsg()
	case errors.As(err, &mem):
		return http.StatusServiceUnavailable, "busy", mem.Error()
	case errors.Is(err, authz.ErrDiskFull):
		return http.StatusInsufficientStorage, "disk_full", err.Error()
	}
	return http.StatusInternalServerError, "server_error", "No se pudo completar la operación."
}

// codeOf es el código de un *Error: el que trae o, sin él, el de su estado, para que la API no conteste un código vacío.
func codeOf(e *Error) string {
	if e.Code != "" {
		return e.Code
	}
	switch e.Status {
	case http.StatusUnauthorized:
		return "unauthorized"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusConflict:
		return "conflict"
	case http.StatusTooManyRequests:
		return "rate_limited"
	case http.StatusBadGateway:
		return "upstream"
	}
	return "invalid_request"
}
