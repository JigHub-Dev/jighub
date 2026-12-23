package vtrabajo

// BoardNew es lo que la isla necesita para «Añadir aquí»: a dónde enviar, a dónde volver y en qué proyectos puede abrir
// issues quien mira.
type BoardNew struct {
	Action   string   `json:"accion"`
	Back     string   `json:"volver"`
	Projects []string `json:"proyectos,omitempty"`
}
