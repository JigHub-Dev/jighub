package packages

import (
	"errors"
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/quota"
	"jighub/internal/tope"
)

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
		return own.Status, own.Code, own.Msg
	case errors.As(err, &full):
		return http.StatusRequestEntityTooLarge, "quota", full.Error()
	case errors.As(err, &big):
		return http.StatusRequestEntityTooLarge, "too_large", "La subida pasa del tope."
	case errors.As(err, &mem):
		return http.StatusServiceUnavailable, "busy", mem.Error()
	case errors.Is(err, authz.ErrDiskFull):
		return http.StatusInsufficientStorage, "disk_full", err.Error()
	}
	return http.StatusInternalServerError, "server_error", "No se pudo completar la operación."
}
