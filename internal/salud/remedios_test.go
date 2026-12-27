package salud

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Lo que está mal dice qué hacer, y según lo que pasó.
func TestRemedioSegunLoQuePaso(t *testing.T) {
	now := time.Now()
	vence := func(clave string, in time.Duration) string {
		return certificate(context.Background(), now, OtroCertificado{Clave: clave, Nombre: clave,
			Vence: func(context.Context) (time.Time, error) { return now.Add(in), nil }}).Remedio
	}
	for _, c := range []struct {
		caso, remedio string
		dice, calla   string
	}{
		{"vencido", vence(Certificado, -time.Hour), "Ya afecta", "Aún no"},
		{"por vencer", vence(CertificadoSitios, 24*time.Hour), "Aún no afecta", "Ya afecta"},
		{"su ajuste", vence(CertificadoJigd, -time.Hour), "JIGHUB_JIGD_PUBLIC_URL", "JIGHUB_BASE_URL"},
		{"copia fuera", backupFailed(Respaldo{OffsiteFailed: true}).Remedio, "OFFSITE_", "probar-restauracion"},
		{"ensayo", backupFailed(Respaldo{RestoreFailed: true}).Remedio, "probar-restauracion", "OFFSITE_"},
	} {
		if !strings.Contains(c.remedio, c.dice) || strings.Contains(c.remedio, c.calla) {
			t.Errorf("%s: %q", c.caso, c.remedio)
		}
	}
}
