package jigd

import (
	"context"
	"errors"
	"regexp"
	"time"

	"jighub/internal/obs"
)

// Métricas de las llamadas a jigd. La etiqueta `op` solo toma los valores de readOnlyOps y writeOps (lista cerrada).
var (
	callDuration = obs.NewHistogram("jighub_jigd_call_duration_seconds", "Duración de las llamadas a jigd, por operación.", "op", obs.LatencyBuckets)                                                          // idioma: no (métrica para quien opera)
	callErrors   = obs.NewCounterVec("jighub_jigd_errors_total", "Llamadas a jigd que fallaron, por operación y tipo (unavailable, timeout, canceled, el código de jigd como NotFound, other).", "op", "type") // idioma: no (métrica para quien opera)
)

func init() {
	obs.Default.Register(callDuration)
	obs.Default.Register(callErrors)
}

// callMedido es Call (tapado.go) sin tapar: pasa las compuertas, envía, mide su duración y cuenta los fallos.
func (c *Client) callMedido(ctx context.Context, op string, args map[string]any, out any) error {
	if err := admit(ctx, op, args); err != nil {
		return err
	}
	if err := c.trunkGate(ctx, op, args); err != nil {
		return err
	}
	if err := c.reviewGate(ctx, op, args); err != nil {
		return err
	}
	if err := c.freezeGate(ctx, op, args); err != nil {
		return err
	}
	if project, _ := args["project"].(string); project != "" {
		if err := c.holds(op, project, args); err != nil {
			return err
		}
	}
	if !readOnlyOps[op] && !writeOps[op] {
		return c.call(ctx, op, args, out) // la rechaza sin tocar la red; no se mide
	}
	start := time.Now()
	err := linkedRefusal(frozenRefusal(c.call(ctx, op, args, out)))
	if op == "project_delete" && err == nil {
		c.Forget()
	}
	callDuration.Observe(op, time.Since(start))
	if err != nil {
		callErrors.Inc(op, errorType(err))
		noteUnanswered(ctx, err)
	}
	return err
}

var codeShape = regexp.MustCompile(`^[A-Za-z]{1,32}$`)

// errorType clasifica un fallo con pocos valores posibles.
func errorType(err error) string {
	var je *Error
	switch {
	case errors.As(err, &je):
		if codeShape.MatchString(je.Code) {
			return je.Code
		}
		return "other"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, ErrUnavailable):
		return "unavailable"
	}
	return "other"
}
