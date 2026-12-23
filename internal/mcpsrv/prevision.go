package mcpsrv

// La previsión del enjambre en swarm_status y swarm_report: las frases ya vienen armadas de la API.

// forecastOut es `forecast` de la API.
type forecastOut struct {
	Note    string            `json:"note"`
	Queue   *reportedSummary  `json:"queue"`
	Spend   *reportedSummary  `json:"spend"`
	Budgets []reportedSummary `json:"budgets"`
	Omitted int               `json:"budgets_omitted"`
}

// write escribe la previsión; sin ella no escribe nada. Las frases llevan nombres de agentes: van en una línea y limpias.
func (f *forecastOut) write(t *text, mark string) {
	if f == nil {
		return
	}
	t.line("%sCuánto queda (estimación):", mark)
	for _, x := range []*reportedSummary{f.Queue, f.Spend} {
		if x != nil {
			t.line("  %s", t.inline(x.Summary, 400))
		}
	}
	for _, x := range f.Budgets {
		t.line("  %s", t.inline(x.Summary, 400))
	}
	if f.Omitted > 0 {
		t.line("  Presupuestos sin contar: %d.", f.Omitted)
	}
	t.line("  %s", t.inline(f.Note, 400))
}
