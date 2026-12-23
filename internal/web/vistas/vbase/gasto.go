package vbase

import (
	"jighub/internal/estadisticas"
	"jighub/internal/presupuesto"
	"jighub/internal/store"
)

// TokenUsageVM es la página /{org}/{proj}/gasto.
type TokenUsageVM struct {
	Page
	Days  int
	Total int64
	// Member: quien mira es miembro. Sin serlo no se leen Rows ni los presupuestos.
	Member bool
	Rows   []store.TokenUsageSummaryRow
	Yield  estadisticas.Rinde // solo para miembros
	// La imagen para el README (gasto_imagen.go): solo la ve y la cambia una persona dueña.
	CanImage  bool
	ImageDays int  // 0: apagada
	Public    bool // solo un proyecto público la sirve
	Markdown  string
	// El presupuesto (presupuesto.go).
	Budgets       []presupuesto.State
	BudgetsFailed bool
	CanBudget     bool
}

// tokenCount escribe una cifra con los miles separados: 1.234.567.
func TokenCount(n int64) string { return presupuesto.Count(n) }
