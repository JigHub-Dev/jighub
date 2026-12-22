package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/md"
)

// failLimit contesta a una escritura que los topes de texto negaron (accounts.TextLimit) o cuyo texto no se pudo leer, y dice
// si lo hizo.
func failLimit(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, md.ErrUnreadable):
		fail(w, http.StatusUnprocessableEntity, "text_too_complex", md.ErrUnreadable.Error())
		return true
	case errors.Is(err, md.ErrUnavailable):
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "text_not_read", md.ErrUnavailable.Error())
		return true
	}
	var e *accounts.Error
	if !errors.As(err, &e) {
		return false
	}
	switch e.Kind {
	case accounts.KindRate:
		w.Header().Set("Retry-After", strconv.Itoa(int(e.Retry/time.Second)+1))
		fail(w, http.StatusTooManyRequests, "rate_limited", e.Msg)
	case accounts.KindConflict:
		fail(w, http.StatusConflict, "project_text_full", e.Msg)
	default:
		return false
	}
	return true
}
