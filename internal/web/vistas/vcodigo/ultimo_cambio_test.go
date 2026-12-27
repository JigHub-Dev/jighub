package vcodigo

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/web/vistas/vbase"
)

// El último cambio de un archivo subido desde git nombra a quien escribió la confirmación, no a quien la subió.
func TestElUltimoCambioDeLoSubidoDesdeGitEsDelAutorDeGit(t *testing.T) {
	var b strings.Builder
	lc := &vbase.LastChange{Tx: 3, Agent: "quien-subio", GitAuthor: "Ana Pérez", Motive: "Portada", At: time.Unix(1000, 0)}
	if err := lastChangeLine(vbase.ProjectRef{}, lc).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); !strings.Contains(got, "Ana Pérez") || strings.Contains(got, "quien-subio") {
		t.Errorf("último cambio: %s", got)
	}
}
