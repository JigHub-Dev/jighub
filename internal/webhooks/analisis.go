package webhooks

import (
	"context"
	"log/slog"

	"jighub/internal/analysis"
	"jighub/internal/store"
)

// AnalysisAlert es el evento analysis.security (analysis.Service.OnAlert): solo cuentas, el nombre de la herramienta ya sin
// formato y la página, sin nada más del informe. No pasa por el registro de eventos (`events`), que leen más personas que
// quienes ven los resultados: llega únicamente a los webhooks que lo marcaron.
func (b Bridge) AnalysisAlert(ctx context.Context, p store.Project, actor string, a analysis.Alert) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, err := b.S.q.OrgByID(ctx, p.OrgID)
	if err != nil {
		slog.Debug("webhooks: sin organización", "error", err)
		return
	}
	b.S.Emit(ctx, Event{Org: org, Project: p, Type: AnalysisSecurity, Actor: actor, Data: map[string]any{
		"tx": a.Tx, "count": a.Count, "critical": a.Critical, "high": a.High, "tool": a.Tool,
		"url": b.S.ProjectURL(org, p, "/analisis"),
	}})
}

// AnalysisRegression es el evento analysis.regression (analysis.Service.OnRegression): la cobertura del tronco baja o hay
// errores nuevos. Como analysis.security: solo cuentas y nombres sin formato, y solo a los webhooks que lo marcaron.
func (b Bridge) AnalysisRegression(ctx context.Context, p store.Project, actor string, r analysis.Regression) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, err := b.S.q.OrgByID(ctx, p.OrgID)
	if err != nil {
		slog.Debug("webhooks: sin organización", "error", err)
		return
	}
	b.S.Emit(ctx, Event{Org: org, Project: p, Type: AnalysisRegression, Actor: actor, Data: map[string]any{
		"tx": r.Tx, "what": r.What, "count": r.Count, "tool": r.Tool, "before": r.Before, "after": r.After,
		"url": b.S.ProjectURL(org, p, "/analisis"),
	}})
}
