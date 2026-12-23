package mcpsrv

import (
	"context"
	"strconv"
)

type deploymentMetricsInput struct {
	Project     string `json:"project" jsonschema:"org/proyecto"`
	Environment string `json:"environment" jsonschema:"nombre del entorno"`
	Days        int    `json:"days,omitempty" jsonschema:"ventana en días, 30 si no se dice"`
}

func (s *session) deploymentMetrics(ctx context.Context, in deploymentMetricsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	name, err := segment(in.Environment, "environment")
	if err != nil {
		return "", err
	}
	path := base + "/environments/" + name + "/metrics"
	if in.Days > 0 {
		path += "?days=" + strconv.Itoa(in.Days)
	}
	var d struct {
		Days        int     `json:"days"`
		Deployments int     `json:"deployments"`
		PerWeek     float64 `json:"per_week"`
		Failed      int     `json:"failed"`
		Rollbacks   int     `json:"rollbacks"`
		FailureRate float64 `json:"failure_rate"`
		Changes     int     `json:"changes"`
		Lead        int64   `json:"lead_time_seconds"`
	}
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("Últimos %d días: %d despliegues (%.1f por semana), %d fallidos, %d vueltas atrás (%.0f %% sale mal).", d.Days, d.Deployments, d.PerWeek, d.Failed, d.Rollbacks, d.FailureRate*100)
	if d.Changes > 0 {
		t.line("Del tronco al entorno: %.1f horas de mediana, con %d cambios.", float64(d.Lead)/3600, d.Changes)
	}
	return t.finish(), nil
}
