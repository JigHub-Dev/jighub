package vtrabajo

// tbBulkVM es lo que la barra de «cambiar los marcados» necesita.
type TbBulkVM struct {
	Back string
	// Issues: entre los ítems a la vista hay issues de un proyecto donde quien mira puede cambiarlos.
	Issues     bool
	Labels     []string
	Milestones []string
	People     []string
}
