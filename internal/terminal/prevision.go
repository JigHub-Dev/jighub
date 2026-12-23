package terminal

// La previsión del enjambre en «jh enjambre» y «jh enjambre parte»: las frases ya vienen armadas de la API.

// previsionDicha es `forecast` de la API.
type previsionDicha struct {
	Note    string          `json:"note"`
	Queue   *fraseDelParte  `json:"queue"`
	Spend   *fraseDelParte  `json:"spend"`
	Budgets []fraseDelParte `json:"budgets"`
	Omitted int             `json:"budgets_omitted"`
}

func (p *peticion) pintarPrevision(x *previsionDicha, sangria string) {
	if x == nil {
		return
	}
	p.di("\n%sCuánto queda (estimación)", sangria)
	for _, f := range []*fraseDelParte{x.Queue, x.Spend} {
		if f != nil {
			p.di("%s  %s", sangria, linea(f.Summary))
		}
	}
	for _, b := range x.Budgets {
		p.di("%s  %s", sangria, linea(b.Summary))
	}
	if x.Omitted > 0 {
		p.di("%s  Presupuestos sin contar: %d.", sangria, x.Omitted)
	}
	p.di("%s  %s", sangria, linea(x.Note))
}
