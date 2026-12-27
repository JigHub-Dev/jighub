package idioma

import (
	"context"
	"strconv"
	"strings"
	"time"

	"jighub/internal/fecha"
)

// Numero escribe un entero: «1,234» en inglés; en español, «1234», y el punto de millar solo desde 10 000.
func Numero(ctx context.Context, n int) string {
	s := strconv.Itoa(n)
	sep, desde := ",", 4
	if Actual(ctx) == ES {
		sep, desde = ".", 5
	}
	signo := ""
	if n < 0 {
		signo, s = "-", s[1:]
	}
	if len(s) < desde {
		return signo + s
	}
	var b strings.Builder
	b.WriteString(signo)
	i := len(s) % 3
	if i == 0 {
		i = 3
	}
	b.WriteString(s[:i])
	for ; i < len(s); i += 3 {
		b.WriteString(sep)
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

// Dia escribe «Dec 21, 2026» o «21 dic 2026»; vacío si no hay fecha. Como internal/fecha, no cambia de zona horaria.
func Dia(ctx context.Context, t time.Time) string {
	if Actual(ctx) == ES || t.IsZero() {
		return fecha.Dia(t)
	}
	return t.Format("Jan 2, 2006")
}

// DiaHora añade la hora.
func DiaHora(ctx context.Context, t time.Time) string {
	if Actual(ctx) == ES || t.IsZero() {
		return fecha.DiaHora(t)
	}
	return t.Format("Jan 2, 2006, 15:04")
}

// Limite escribe, en UTC, el instante en que algo deja de valer; las 00:00 son las 24:00 del día anterior.
func Limite(ctx context.Context, t time.Time) string {
	if Actual(ctx) == ES || t.IsZero() {
		return fecha.Limite(t)
	}
	t = t.UTC()
	if t.Equal(t.Truncate(24 * time.Hour)) {
		return Dia(ctx, t.AddDate(0, 0, -1)) + " at 24:00 UTC"
	}
	return Dia(ctx, t) + " at " + t.Format("15:04") + " UTC"
}

// Tamano escribe un tamaño en bytes, «1.5 MB» o «1,5 MB».
func Tamano(ctx context.Context, n int64) string {
	if n < 1024 {
		return strconv.FormatInt(n, 10) + " B"
	}
	v, u := float64(n)/1024, " KB"
	if n >= 1<<20 {
		v, u = float64(n)/(1<<20), " MB"
	}
	s := strconv.FormatFloat(v, 'f', 1, 64)
	if Actual(ctx) == ES {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s + u
}
