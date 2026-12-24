package vrevision

import (
	"github.com/google/uuid"
	"jighub/internal/issues"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"strings"
)

// AgentQueueVM es el dato de la página de la cola de agentes («Cola» a secas es la de land, cola.go).
type AgentQueueVM struct {
	vbase.Page
	Base   string // /org/proyecto/issues
	Items  []issues.QueueItem
	Triage bool
	Me     uuid.UUID
	Hours  int // el plazo de lo tomado en este proyecto
	// Pause: el reparto pausado; el valor cero es que se reparte.
	Pause issues.QueuePause
	// Why: por qué no se lleva nadie cada tarea libre (internal/porque).
	Why map[int][]string
	// Stopped: los agentes a los que la cola no da tareas por reversiones (cortacircuitos.go).
	Stopped []issues.BreakerStop
	// Exhausted: los que agotaron sus intentos, con su historia; solo para quien los puede devolver.
	Exhausted []ExhaustedRow
	// CanLimits: puede cambiar el plazo y los topes.
	CanLimits bool
}

// CanRelease dice si a quien mira se le ofrece soltar ese issue.
func (vm AgentQueueVM) CanRelease(i issues.QueueItem) bool {
	is := func(id *uuid.UUID) bool { return id != nil && *id == vm.Me }
	return !vm.ProjectArchived() && i.Holder != "" && (vm.Triage || is(i.HolderUser) || is(i.HolderOwner))
}

// ExhaustedRow es un issue que agotó sus intentos, con ellos.
type ExhaustedRow struct {
	Item    issues.QueueItem
	History []issues.Attempt
}

// capValue es un tope en su campo; vacío sin él.
func capValue(n int64) string {
	if n <= 0 {
		return ""
	}
	return strconv.FormatInt(n, 10)
}

// queueFitText es a quién pide el issue, en una línea; "" si no pide nada.
func queueFitText(i issues.QueueItem) string {
	var parts []string
	if len(i.Needs) > 0 {
		parts = append(parts, "Pide: "+strings.Join(i.Needs, ", "))
	}
	if i.Size > 0 {
		parts = append(parts, "talla "+issues.SizeLabel(i.Size))
	}
	if i.Level > 0 {
		parts = append(parts, "nivel "+issues.LevelLabel(i.Level)+" o más")
	}
	if len(i.Folders) > 0 {
		parts = append(parts, "carpetas "+strings.Join(i.Folders, ", "))
	}
	return strings.Join(parts, " · ")
}
