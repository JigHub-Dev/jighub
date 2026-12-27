// Package fecha escribe las fechas que lee una persona. Los formatos de API, CSV, JSON, formularios y atributos datetime no
// pasan por aquí. No cambia de zona horaria: quien llama decide si la fecha va en local, en UTC o es un día sin hora.
package fecha

import (
	"fmt"
	"time"
)

var meses = [...]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}

// Dia escribe «21 dic 2026»; vacío si no hay fecha.
func Dia(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return fmt.Sprintf("%d %s %d", t.Day(), meses[t.Month()-1], t.Year())
}

// DiaHora escribe «21 dic 2026, 18:29», para donde la hora importa; vacío si no hay fecha.
func DiaHora(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return Dia(t) + t.Format(", 15:04")
}

// Limite escribe, en UTC, el instante en que algo deja de valer. Las 00:00 se escriben como las 24:00 del día anterior, que es
// como lo piensa quien eligió el día.
func Limite(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	t = t.UTC()
	if t.Equal(t.Truncate(24 * time.Hour)) {
		return Dia(t.AddDate(0, 0, -1)) + " a las 24:00 UTC" // idioma: no
	}
	return Dia(t) + " a las " + t.Format("15:04") + " UTC" // idioma: no
}
