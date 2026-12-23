package vbase

import (
	"fmt"
	"jighub/internal/automations"
)

// ScheduledVM es la página del trabajo programado.
type ScheduledVM struct {
	Page
	Base string // /org/proyecto
	List []automations.Recurring
	// Person: puede ofrecérsele «lanzar ahora». Land y Settings: lo que pide según lo que haga cada repetición.
	Person, Land, Settings bool
}

// CanLaunch dice si a quien mira se le ofrece lanzar esa repetición.
func (vm ScheduledVM) CanLaunch(r automations.Recurring) bool {
	if !vm.Person || r.Hold != "" {
		return false
	}
	if r.Work() {
		return vm.Land
	}
	return vm.Settings
}

// scheduledWhat dice en llano qué crea.
func scheduledWhat(r automations.Recurring) string {
	switch {
	case len(r.Plan) > 0:
		n := 0
		for _, t := range r.Plan {
			if t.Queue {
				n++
			}
		}
		return fmt.Sprintf("Plan de %d tareas, %d a la cola de agentes", len(r.Plan), n)
	case r.Queue:
		return "Un issue, a la cola de agentes"
	}
	return "Un issue"
}
