package vtrabajo

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/idioma"
	"jighub/internal/issues"
)

// En inglés la caja enseña los calificadores en inglés, y lo que se envía desde ella busca lo mismo que la forma canónica.
func TestLaBusquedaEnInglesBuscaLoMismo(t *testing.T) {
	en := idioma.Con(context.Background(), string(idioma.EN))
	for _, q := range []string{
		"is:open sin:respuesta orden:antiguos",
		`is:open respuesta:del-autor no:etiqueta etiqueta:"good first" -etiqueta:bug asignado:ana hito:v1 algo suelto`,
		"is:closed tipo:idea columna:doing estimacion:3 vence:2026-01-01 agente:* padre:#7 hijos:hechos bloqueado:si bloquea:no cola:si",
		`sin:estimacion sin:vencimiento is:vencido sin:padre autor:ana creado:>2026-01-01 motivo:"no se hará" orden:comentados`,
	} {
		canon := issues.ParseQuery(q).String()
		shown := queryShown(en, canon)
		if got := issues.ParseQuery(shown).String(); got != canon {
			t.Errorf("%q se enseña como %q y eso busca %q", canon, shown, got)
		}
		for _, es := range []string{"etiqueta:", "asignado:", "hito:", "sin:", "orden:", "respuesta:", "autor:"} {
			if strings.Contains(shown, es) {
				t.Errorf("queda %q en español: %q", es, shown)
			}
		}
	}
}
