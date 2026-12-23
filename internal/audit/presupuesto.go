package audit

// Presupuesto de tokens (docs/diseno/PRESUPUESTO-DE-TOKENS.md): lo pone, lo quita y levanta su freno una persona en la web.
const (
	TokenBudgetSet     = "token_budget.set"
	TokenBudgetRemoved = "token_budget.removed"
	TokenBudgetLifted  = "token_budget.lifted"
)
