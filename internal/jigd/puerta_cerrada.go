package jigd

// ClosedGate es una negativa con la puerta de entrada cerrada para quien escribe: la de jighub (tokens.PuedeEntrar, un tope de
// agente) o la de jig por una congelación (frozenRefusal). No se aplicó nada. Su motivo está escrito para la persona y el agente.
type ClosedGate struct{ Motivo string }

func (e *ClosedGate) Error() string { return "jighub no deja entrar: " + e.Motivo } // idioma: no, registro

// UserMessage hace que Plain enseñe el motivo tal cual.
func (e *ClosedGate) UserMessage() string { return e.Motivo }

// Unwrap deja que quien mira códigos lo trate como una negativa sin nada aplicado.
func (e *ClosedGate) Unwrap() error {
	return &Error{Op: "land", Code: "Forbidden", Message: e.Motivo, NotApplied: true}
}
