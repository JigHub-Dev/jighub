package billing

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"jighub/internal/fecha"
)

// Money escribe un importe en centavos como «1.500,00 USD» (separador de miles con punto, decimales con coma).
func Money(cents int32, currency string) string {
	n := int64(cents)
	sign := ""
	if n < 0 {
		sign, n = "-", -n
	}
	whole := fmt.Sprint(n / 100)
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	return fmt.Sprintf("%s%s,%02d %s", sign, b.String(), n%100, currency)
}

// day escribe la fecha en UTC, igual para todos.
func day(t time.Time) string { return fecha.Dia(t.UTC()) }

// Day es day para las pantallas.
func Day(t time.Time) string { return day(t) }

// Lines lee las líneas de una factura.
func Lines(raw []byte) []InvoiceLine {
	var out []InvoiceLine
	_ = json.Unmarshal(raw, &out)
	return out
}
