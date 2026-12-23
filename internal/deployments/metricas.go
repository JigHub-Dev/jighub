package deployments

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// Límites de la ventana de las métricas, en días.
const (
	StatsDays    = 30
	MaxStatsDays = 365
)

// Stats es cuánto y cómo se desplegó en un entorno en los últimos Days días.
type Stats struct {
	Days      int
	Deploys   int // despliegues correctos, las vueltas atrás incluidas
	Failed    int
	Rollbacks int
	Changes   int           // cambios que llegaron por primera vez
	LeadTime  time.Duration // mediana desde que el cambio entró hasta que llegó; cero sin cambios que medir
}

// PerWeek es el promedio de despliegues correctos por semana.
func (s Stats) PerWeek() float64 {
	if s.Days <= 0 {
		return 0
	}
	return float64(s.Deploys) * 7 / float64(s.Days)
}

// FailureRate es la parte de los intentos que falló o hubo que volver atrás, de 0 a 1.
func (s Stats) FailureRate() float64 {
	total := s.Deploys + s.Failed
	if total == 0 {
		return 0
	}
	return float64(s.Failed+s.Rollbacks) / float64(total)
}

// Stats calcula las métricas de env. days fuera de 1..MaxStatsDays usa StatsDays. El permiso (CanView) lo pide quien llama.
func (s *Service) Stats(ctx context.Context, p store.Project, env Environment, days int) (Stats, error) {
	if days < 1 || days > MaxStatsDays {
		days = StatsDays
	}
	since := pgtype.Timestamptz{Time: time.Now().AddDate(0, 0, -days), Valid: true}
	out := Stats{Days: days}
	n, err := s.q.DeploymentCounts(ctx, store.DeploymentCountsParams{ProjectID: p.ID, EnvironmentID: env.ID, Since: since})
	if err != nil {
		return Stats{}, err
	}
	out.Deploys, out.Failed, out.Rollbacks = int(n.Ok), int(n.Failed), int(n.Rollbacks)
	lead, err := s.q.DeploymentLeadTime(ctx, store.DeploymentLeadTimeParams{ProjectID: p.ID, EnvironmentID: env.ID, Since: since})
	if err != nil {
		return Stats{}, err
	}
	out.Changes = int(lead.Changes)
	out.LeadTime = time.Duration(lead.MedianSeconds * float64(time.Second))
	return out, nil
}
