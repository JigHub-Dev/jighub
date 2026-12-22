package jigd

// ClosedGate es una negativa de jighub, no de jig: la puerta de entrada está cerrada para quien escribe (tokens.PuedeEntrar o
// un tope de agente). No entró nada. Su motivo está escrito para la persona y el agente.
type ClosedGate struct{ Motivo string }

func (e *ClosedGate) Error() string { return "jighub no deja entrar: " + e.Motivo }

// UserMessage hace que Plain enseñe el motivo tal cual.
func (e *ClosedGate) UserMessage() string { return e.Motivo }

// Unwrap deja que quien mira códigos lo trate como una negativa sin nada aplicado.
func (e *ClosedGate) Unwrap() error {
	return &Error{Op: "land", Code: "Forbidden", Message: e.Motivo, NotApplied: true}
}
