package web

import (
	"testing"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vbase"
)

// El historial de jig llega del más antiguo al más nuevo; la pantalla lo enseña al revés, con el incidente abierto (si hay) primero.
func TestIncidentesDelRangoSalenDelMasRecienteAlMasAntiguo(t *testing.T) {
	now := time.Now()
	ms := func(ago time.Duration) int64 { return now.Add(-ago).UnixMilli() }
	hist := func(id int64, openedAgo, closedAgo time.Duration) jigd.IncidentHistory {
		return jigd.IncidentHistory{ID: id, Reason: "tests_failed", OpenedMs: ms(openedAgo), ClosedMs: ms(closedAgo)}
	}
	v := jigd.VerifyFull{History: []jigd.IncidentHistory{hist(1, 72*time.Hour, 70*time.Hour), hist(2, 50*time.Hour, 49*time.Hour), hist(3, 5*time.Hour, 4*time.Hour)}}
	ids := func(fs []vbase.IncidenteFila) []int64 {
		var out []int64
		for _, f := range fs {
			out = append(out, f.ID)
		}
		return out
	}
	igual := func(a, b []int64) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}
	desde := now.Add(-30 * 24 * time.Hour)
	if got, n := incidentesDelRango(v, desde, now); n != 3 || !igual(ids(got), []int64{3, 2, 1}) {
		t.Errorf("sin incidente abierto: %v (%d), quería 3, 2, 1", ids(got), n)
	}
	v.Incident = &jigd.Incident{ID: 9, Reason: "tests_failed", OpenedMs: ms(time.Minute)}
	if got, n := incidentesDelRango(v, desde, now); n != 4 || !igual(ids(got), []int64{9, 3, 2, 1}) {
		t.Errorf("con incidente abierto: %v (%d), quería 9, 3, 2, 1", ids(got), n)
	}
}

func TestTiempoRotoSinIncidentesLoDice(t *testing.T) {
	if got := fmtRoto(0, 0); got != "Sin incidentes" {
		t.Errorf("sin incidentes: %q", got)
	}
	if got := fmtRoto(0, 1); got != "menos de 1 s" {
		t.Errorf("un incidente mínimo: %q", got)
	}
}
