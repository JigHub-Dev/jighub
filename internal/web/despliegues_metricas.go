package web

import (
	"fmt"
	"time"

	"jighub/internal/deployments"
)

// leadText es la mediana «del tronco al entorno» como se lee.
func leadText(d time.Duration) string {
	switch {
	case d < time.Hour:
		return plural(int(d.Minutes()), "minuto", "minutos")
	case d < 48*time.Hour:
		return plural(int(d.Hours()), "hora", "horas")
	}
	return plural(int(d.Hours()/24), "día", "días")
}

func statsRate(s deployments.Stats) string { return fmt.Sprintf("%.0f %%", s.FailureRate()*100) }

func statsPerWeek(s deployments.Stats) string { return fmt.Sprintf("%.1f por semana", s.PerWeek()) }
