// Package parte arma «qué hizo el enjambre mientras no miraba»: lo que pasó en un periodo en los proyectos de los que quien lee
// es miembro, con lo que requiere a una persona delante (docs/diseno/PARTE-DEL-ENJAMBRE.md). Lo de «ahora» sale del vistazo
// (internal/vistazo); lo del periodo, del tronco, de jig y de la cola. No guarda nada salvo hasta dónde miró cada cual. Lo usan
// la web y la API; /mcp y `jh` leen de la API.
package parte

import (
	"context"
	"strconv"
	"strings"
	"time"

	"jighub/internal/textos"
)

const (
	// DefaultWindow es el periodo de quien no pide otro y nunca marcó nada como visto.
	DefaultWindow = 24 * time.Hour
	// MaxHours es lo más atrás que se mira: 30 días.
	MaxHours = 720
)

// De dónde salió el periodo (Period.Basis).
const (
	BasisSeen  = "visto"
	BasisSince = "desde"
	BasisHours = "horas"
	BasisDay   = "dia"
)

// ErrPeriod es un periodo mal pedido.
var ErrPeriod = textos.EnjambrePartePeriodoMalPedido

// Period es el tramo que se cuenta, en UTC.
type Period struct {
	Since, Until time.Time
	Basis        string
	Clamped      bool // se pidió más atrás de MaxHours
}

// Parse lee el periodo pedido. seen es hasta dónde marcó la persona como visto; cero si nunca.
func Parse(since, hours string, seen, now time.Time) (Period, error) {
	since, hours = strings.TrimSpace(since), strings.TrimSpace(hours)
	per := Period{Until: now.UTC()}
	switch {
	case hours != "" && since != "":
		return per, ErrPeriod
	case hours != "":
		n, err := strconv.Atoi(hours)
		if err != nil || n < 1 || n > MaxHours {
			return per, ErrPeriod
		}
		per.Since, per.Basis = now.Add(-time.Duration(n)*time.Hour), BasisHours
	case since == "" || since == BasisSeen:
		if seen.IsZero() {
			per.Since, per.Basis = now.Add(-DefaultWindow), BasisDay
		} else {
			per.Since, per.Basis = seen, BasisSeen
		}
	default:
		t, ok := parseTime(since)
		if !ok || t.After(now) {
			return per, ErrPeriod
		}
		per.Since, per.Basis = t, BasisSince
	}
	if oldest := now.Add(-MaxHours * time.Hour); per.Since.Before(oldest) {
		per.Since, per.Clamped = oldest, true
	}
	per.Since = per.Since.UTC()
	return per, nil
}

// parseTime admite RFC 3339 y lo que manda un campo de fecha y hora, que se toma como UTC.
func parseTime(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04", "2006-01-02 15:04"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// Stamp es una hora como se escribe en el parte.
func Stamp(t time.Time) string { return t.UTC().Format("2006-01-02 15:04") + " UTC" }

// Sentence dice en una frase qué tramo se cuenta.
func (p Period) Sentence(ctx context.Context) string {
	var s string
	switch p.Basis {
	case BasisSeen:
		s = textos.EnjambreParteDesdeVisto.T(ctx, Stamp(p.Since))
	case BasisDay:
		s = textos.EnjambreParteUltimas24.T(ctx, Stamp(p.Since))
	default:
		s = textos.EnjambreParteDesdeEl.T(ctx, Stamp(p.Since))
	}
	if p.Clamped {
		s += textos.EnjambreParteNoMasDe30.T(ctx)
	}
	return s + "."
}

// FileName es el nombre con el que se baja un informe: de qué es y hasta qué día llega.
func FileName(what string, p Period) string {
	return "parte-" + what + "-" + p.Until.UTC().Format("2006-01-02") + ".md"
}
