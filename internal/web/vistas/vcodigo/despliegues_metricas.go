package vcodigo

import (
	"fmt"
	"time"

	"jighub/internal/deployments"
	"jighub/internal/web/vistas/vbase"
)

// leadText es la mediana «del tronco al entorno» como se lee.
func leadText(d time.Duration) string {
	switch {
	case d < time.Hour:
		return vbase.Plural(int(d.Minutes()), "minuto", "minutos")
	case d < 48*time.Hour:
		return vbase.Plural(int(d.Hours()), "hora", "horas")
	}
	return vbase.Plural(int(d.Hours()/24), "día", "días")
}

func statsRate(s deployments.Stats) string { return fmt.Sprintf("%.0f %%", s.FailureRate()*100) }

func statsPerWeek(s deployments.Stats) string { return fmt.Sprintf("%.1f por semana", s.PerWeek()) }
