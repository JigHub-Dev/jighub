package salud

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/deps/osv"
)

// El fallo de la base de vulnerabilidades se ve en Administración, con sus ecosistemas y su motivo.
func TestElFalloDeLaBaseDeVulnerabilidadesSeVe(t *testing.T) {
	if h := vulnerabilities(nil); h.Estado != Bien {
		t.Errorf("sin fallos: %+v", h.Senal)
	}
	at := time.Date(2026, 5, 1, 18, 9, 0, 0, time.UTC)
	h := vulnerabilities([]osv.Failure{{Ecosystem: osv.Go, Error: "no cabe", At: at.Add(-time.Hour)},
		{Ecosystem: osv.PyPI, Error: "la descarga contestó 503", At: at}, {Ecosystem: osv.NPM, Error: "no cabe", At: at}})
	if h.Estado != Mal || h.soloPanel || h.Remedio == "" {
		t.Fatalf("con fallos: %+v", h.Senal)
	}
	for _, want := range []string{"2026-05-01 18:09", "Go, npm: no cabe", "PyPI: la descarga contestó 503"} {
		if !strings.Contains(h.Detalle, want) {
			t.Errorf("el detalle no dice %q: %s", want, h.Detalle)
		}
	}
	// Se puede silenciar y elegir a quién avisa, como las demás.
	if _, ok := comprobacionDe(Vulnerabilidades); !ok || NombreIn(context.Background(), Vulnerabilidades) == Vulnerabilidades {
		t.Error("no está entre las comprobaciones que avisan")
	}
}
