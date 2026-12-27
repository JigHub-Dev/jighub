package vtrabajo

import "jighub/internal/web/vistas/vbase"

// IssuePlanVM es el dato del formulario de un plan.
type IssuePlanVM struct {
	vbase.Page
	Base string // /org/proyecto/issues
	// Under es el issue que se parte en tareas (0: «Nuevo plan», con padre nuevo); UnderTitle, su título.
	Under      int
	UnderTitle string
	PlanTitle  string
	PlanBody   string
	PlanText   string
	Queue      bool   // meter las tareas en la cola
	CanQueue   bool   // quien mira es una persona
	Key        string // identifica el formulario: repetir el mismo envío no crea otro plan
	Problems   []string
	Summary    string // lo que se creará; vacío antes de la vista previa
	Rows       []PlanRowV
}

// planRow es una tarea en la vista previa.
type PlanRowV struct {
	N      int
	Title  string
	Body   string
	After  string
	Labels string
	Queue  string
}

// Action es adónde se manda el formulario.
func (vm IssuePlanVM) Action() string {
	if vm.Under > 0 {
		return vm.Base + "/" + vbase.Nstr(vm.Under) + "/plan"
	}
	return vm.Base + "/plan"
}
