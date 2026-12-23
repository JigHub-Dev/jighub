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
	if failHeld(w, err) { // primeras.go
		return true
	}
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
	d, capped := textCap(e)
	switch e.Kind {
	case accounts.KindRate:
		d.RetryAfter = int(e.Retry/time.Second) + 1
		if capped {
			failCap(w, http.StatusTooManyRequests, "rate_limited", e.Msg, d)
			return true
		}
		w.Header().Set("Retry-After", strconv.Itoa(d.RetryAfter))
		fail(w, http.StatusTooManyRequests, "rate_limited", e.Msg)
	case accounts.KindConflict:
		switch e.Reason {
		case accounts.ReasonOpenCap: // details dice qué tope paró: el del proyecto o el de su organización
			d.Scope = "project"
			failCap(w, http.StatusConflict, "open_limit_reached", e.Msg, d)
		case accounts.ReasonOrgOpenCap:
			d.Scope = "organization"
			failCap(w, http.StatusConflict, "open_limit_reached", e.Msg, d)
		default:
			if capped {
				failCap(w, http.StatusConflict, "project_text_full", e.Msg, d)
				return true
			}
			fail(w, http.StatusConflict, "project_text_full", e.Msg)
		}
	default:
		return false
	}
	return true
}

// textCap son las cifras del tope que trae e, si las trae.
func textCap(e *accounts.Error) (capDetails, bool) {
	t := e.Tope
	if t == nil {
		return capDetails{}, false
	}
	return capDetails{Resource: t.Resource, Limit: t.Limit, Used: t.Used, Unit: t.Unit, Window: waitSeconds(t.Window), How: t.How}, true
}
