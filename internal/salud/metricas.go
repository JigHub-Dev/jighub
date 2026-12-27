package salud

// Lo que las comprobaciones miden y no sale de otro sitio de /metrics, para alertar con Prometheus. Lo demás (jigd, cola,
// respaldos, trabajos) ya tiene sus series.

import (
	"context"
	"time"

	"jighub/internal/obs"
)

// Gauges son las series de disco, memoria, certificado y correo. Lo que no se puede medir no sale: un 0 dispararía alertas.
func (v *Vigia) Gauges(ctx context.Context) []obs.Gauge {
	var out []obs.Gauge
	if v.Disco != nil {
		if pct, err := v.Disco(); err == nil {
			out = append(out, obs.Gauge{Name: "jighub_disk_used_ratio", Help: "Parte ocupada del disco de los datos de jighub, de 0 a 1.", Value: float64(pct) / 100}) // idioma: no
		}
	}
	if v.Memoria != nil {
		if free, err := v.Memoria(); err == nil {
			out = append(out, obs.Gauge{Name: "jighub_memory_available_ratio", Help: "Parte disponible de la memoria del servidor, de 0 a 1.", Value: float64(free) / 100}) // idioma: no
		}
	}
	var first time.Time // el que antes vence
	for _, c := range v.certificados() {
		if until, err := c.Vence(ctx); err == nil && (first.IsZero() || until.Before(first)) {
			first = until
		}
	}
	if !first.IsZero() {
		out = append(out, obs.Gauge{Name: "jighub_tls_certificate_expiry_timestamp_seconds", Help: "Momento (epoch) en que vence el primero de los certificados que vigila jighub.", Value: float64(first.Unix())}) // idioma: no
	}
	if v.CorreoFallos != nil {
		n, _ := v.CorreoFallos()
		out = append(out, obs.Gauge{Name: "jighub_mail_consecutive_failures", Help: "Envíos de correo seguidos que han fallado en este proceso.", Value: float64(n)}) // idioma: no
	}
	return out
}
