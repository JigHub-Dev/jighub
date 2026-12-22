package jigd

import (
	"encoding/json"
	"errors"
	"time"
)

// CopyRetry dice si tras ese fallo una copia se vuelve a pedir más tarde, y cuánto pide esperar jig (0 si no lo dice). Son los
// topes de copias (`copies`, `identity_copies`), los de red (`requests`, `identity_requests`) y el Busy sin motivo. Este último
// jig lo contesta también para siempre si el origen no abre (unexplained): quien repite lo cuenta aparte y se rinde pronto.
func CopyRetry(err error) (after time.Duration, unexplained, ok bool) {
	after, reason, ok := busyReason(err)
	switch {
	case !ok:
	case reason == "":
		return after, true, true
	case reason == "copies" || reason == "identity_copies" || reason == "requests" || reason == "identity_requests":
		return after, false, true
	}
	return 0, false, false
}

// copiesBusy dice si jig no copió porque ya hay demasiadas copias a la vez: eso no se reintenta dentro de una petición.
func copiesBusy(err error) bool {
	_, reason, _ := busyReason(err)
	return reason == "copies" || reason == "identity_copies"
}

func busyReason(err error) (after time.Duration, reason string, ok bool) {
	var e *Error
	if !errors.As(err, &e) || e.Code != "Busy" {
		return 0, "", false
	}
	var d struct {
		Reason     string `json:"reason"`
		RetryAfter uint32 `json:"retry_after_s"`
	}
	if len(e.Details) > 0 {
		_ = json.Unmarshal(e.Details, &d) // sin motivo legible cuenta como sin motivo
	}
	if after = e.RetryAfter; after <= 0 {
		after = time.Duration(d.RetryAfter) * time.Second
	}
	return after, d.Reason, true
}
