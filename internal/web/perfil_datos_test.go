package web

import (
	"strings"
	"testing"
	"time"

	"jighub/internal/community"
)

func TestCalendarioEnseñaLoRevertidoSinSumarlo(t *testing.T) {
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)
	c := calendar(map[string]community.Activity{
		"2026-12-21": {Reverted: 2},
		"2026-12-18": {Proposals: 1, Issues: 1, Reviews: 2},
	}, now)
	if c.Total != 4 || c.Reverted != 2 || c.Reviews != 2 || len(c.Active) != 2 {
		t.Fatalf("totales: %+v", c)
	}
	if !strings.HasPrefix(c.Active[0], "2 revertidos") || !strings.Contains(c.Active[1], "1 issue resuelto, 1 propuesta unida, 2 revisiones") {
		t.Errorf("textos: %v", c.Active)
	}
}

func TestCalendarYear(t *testing.T) {
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC) // lunes
	c := calendar(map[string]community.Activity{
		"2026-12-21": {Lands: 4},
		"2026-03-02": {Lands: 1, Issues: 1, Proposals: 1},
		"2024-01-01": {Lands: 9}, // fuera del año
	}, now)
	if c.Total != 7 || c.Lands != 5 || c.Issues != 1 || c.Proposals != 1 {
		t.Fatalf("totales: %+v", c)
	}
	if len(c.Days) != 52*7+1 {
		t.Fatalf("53 columnas que acaban hoy: %d días", len(c.Days))
	}
	last := c.Days[len(c.Days)-1]
	if last.Level != "4" || !strings.HasPrefix(last.Title, "4 cambios") || !strings.Contains(last.Title, "21 de diciembre de 2026") {
		t.Errorf("hoy: %+v", last)
	}
	if len(c.Active) != 2 || !strings.HasPrefix(c.Active[0], "4 cambios") {
		t.Errorf("los días con algo, lo último primero: %v", c.Active)
	}
	for i := 1; i < len(c.Months); i++ {
		if c.Months[i].X == c.Months[i-1].X {
			t.Errorf("rótulos de mes encimados: %v", c.Months)
		}
	}
}
