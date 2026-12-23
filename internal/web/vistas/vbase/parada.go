package vbase

// swarmHaltVM es el estado de parada que enseña la pantalla Enjambre.
type SwarmHaltVM struct {
	Halted bool
	Reason string
	By     string
	Since  string
}

// Note dice desde cuándo, quién y por qué.
func (h SwarmHaltVM) Note() string {
	note := "Desde " + h.Since
	if h.By != "" {
		note += ", por @" + h.By
	}
	note += "."
	if h.Reason != "" {
		note += " Motivo: " + h.Reason
	}
	return note
}
