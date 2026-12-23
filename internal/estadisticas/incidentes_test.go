package estadisticas

import (
	"testing"
	"time"

	"jighub/internal/jigd"
)

// Lo cerrado cuenta en el periodo en que se cerró, lo descartado no es una recuperación y las semanas van de lunes a lunes.
func TestMetricasDeIncidentes(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) // miércoles
	ms := func(day, hour int) int64 { return time.Date(2026, 12, day, hour, 0, 0, 0, time.UTC).UnixMilli() }
	closed := func(id int64, a, b int64) jigd.IncidentHistory {
		return jigd.IncidentHistory{Incident: jigd.Incident{ID: id, OpenedMs: a}, ClosedMs: b}
	}
	dismissed := closed(2, ms(16, 0), ms(16, 1))
	dismissed.Dismissed = &jigd.Dismissal{Agent: "a", Reason: "r"}
	v := jigd.VerifyFull{
		Incident: &jigd.Incident{ID: 4, OpenedMs: ms(23, 11)},
		History:  []jigd.IncidentHistory{closed(1, ms(20, 23), ms(21, 2)), dismissed, closed(3, ms(22, 0), 0)},
		Stats:    jigd.VerifyStats{Incidents: 6},
	}
	m := MetricasDeIncidentes(v, now, 14, AgrupaSemana)
	if m.AbiertosAhora != 1 || m.SinCierre != 1 || m.Ocultos != 2 || m.CompletoDesde.Day() != 16 {
		t.Fatalf("totales: %+v", m)
	}
	if m.Total.Abiertos != 4 || m.Total.Recuperados != 1 || m.Total.Descartados != 1 || m.Total.Media != 3*time.Hour || m.Total.Roto != 5*time.Hour {
		t.Fatalf("rango: %+v", m.Total)
	}
	last := m.Periodos[len(m.Periodos)-1]
	if last.Desde.Weekday() != time.Monday || last.Recuperados != 1 || last.Roto != 3*time.Hour || !last.Hasta.Equal(now) {
		t.Fatalf("última semana: %+v", last)
	}
}
