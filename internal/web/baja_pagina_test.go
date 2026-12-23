package web

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vcuentas"
)

// La página final de borrar la cuenta dice qué quedó de cada proyecto, también el que se borró sin respaldo.
func TestLaCuentaBorradaDiceQueQuedoDeCadaProyecto(t *testing.T) {
	var out strings.Builder
	notice := deletedNotice("Casa", jigd.Deleted{BackupSkipped: "over_cap"})
	if err := vcuentas.AccountClosedPage("cuenta-borrada-abc", []string{notice}).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Casa", "no se puede recuperar", "cuenta-borrada-abc"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("falta %q en la página", want)
		}
	}
}
