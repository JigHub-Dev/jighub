package issues

// Por qué no se reparte un issue de la cola, como clase: para contar lo parado de muchos proyectos sin leer frases. La frase
// sigue siendo la de QueueItem.Waiting.

// Las clases de WaitingCause.
const (
	CauseQuestion      = "question"
	CauseExhausted     = "exhausted"
	CauseChanged       = "changed"
	CauseAssigned      = "assigned"
	CauseUnmatched     = "unmatched"
	CauseBlocked       = "blocked"
	CauseParts         = "sub_issues"
	CauseAwaitingTests = "awaiting_tests"
	CauseQueuePaused   = "queue_paused"
	CausePlanPaused    = "plan_paused"
	CauseCapped        = "capped"
	CauseClash         = "clash"
	CauseOther         = "other"
)

// causes va en el orden en que se enseñan: primero lo que no se mueve sin una persona.
var causes = []struct{ cause, label string }{
	{CauseQuestion, "esperan que una persona conteste"},
	{CauseExhausted, "agotaron sus intentos"},
	{CauseCapped, "pasaron su tope de tokens o de tiempo"},
	{CauseChanged, "cambió su texto: hay que volver a ponerlos"},
	{CauseAssigned, "asignados a otro"},
	{CauseUnmatched, "ninguno de los que piden puede tomarlos"},
	{CauseBlocked, "bloqueados por otro issue"},
	{CauseParts, "repartidos, esperan sus sub-issues"},
	{CauseAwaitingTests, "entregados, esperando las pruebas"},
	{CauseQueuePaused, "con el reparto pausado"},
	{CausePlanPaused, "en un plan en pausa"},
	{CauseClash, "comparten carpetas con alguien"},
	{CauseOther, "por otro motivo"},
}

// WaitingCause es la clase de Waiting; "" si se puede tomar o alguien lo tiene. El orden es el de Waiting.
func (i QueueItem) WaitingCause() string {
	switch {
	case i.Waiting() == "":
		return ""
	case i.Changed:
		return CauseChanged
	case i.Exhausted():
		return CauseExhausted
	case i.Awaiting:
		return CauseAwaitingTests
	case i.Cap.Over():
		return CauseCapped
	case i.Blocked:
		return CauseBlocked
	case i.Asking:
		return CauseQuestion
	case i.Others != "":
		return CauseAssigned
	case i.partsBusy(""):
		return CauseParts
	case i.Paused:
		return CauseQueuePaused
	case i.PlanPaused != 0:
		return CausePlanPaused
	case i.Hold:
		return CauseClash
	case i.Unmatched != "":
		return CauseUnmatched
	}
	return CauseOther
}

// CauseRank es el puesto de una clase al enseñarlas: menor, antes.
func CauseRank(cause string) int {
	for n, c := range causes {
		if c.cause == cause {
			return n
		}
	}
	return len(causes)
}

// CauseLabel es la clase en palabras, para ir detrás de un número.
func CauseLabel(cause string) string {
	if n := CauseRank(cause); n < len(causes) {
		return causes[n].label
	}
	return cause
}
