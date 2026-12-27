package vrevision

import (
	"context"
	"github.com/google/uuid"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/textos"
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

// colaPalabras son las palabras de prioridad, talla y nivel que da internal/issues; el formulario las manda en español.
var colaPalabras = map[string]idioma.Texto{
	"alta":    textos.RevisionCompararColaAlta,       // idioma: no
	"normal":  textos.RevisionCompararColaNormal,     // idioma: no
	"baja":    textos.RevisionCompararColaBaja,       // idioma: no
	"pequeña": textos.RevisionCompararColaPequena,    // idioma: no
	"mediana": textos.RevisionCompararColaMediana,    // idioma: no
	"grande":  textos.RevisionCompararColaGrande,     // idioma: no
	"bajo":    textos.RevisionCompararColaNivelBajo,  // idioma: no
	"medio":   textos.RevisionCompararColaNivelMedio, // idioma: no
	"alto":    textos.RevisionCompararColaNivelAlto,  // idioma: no
}

// colaTallas son los valores del formulario.
var colaTallas = []string{"pequeña", "mediana", "grande"} // idioma: no

// colaPalabra es la palabra en el idioma de quien mira.
func colaPalabra(ctx context.Context, es string) string {
	if t, ok := colaPalabras[es]; ok {
		return t.T(ctx)
	}
	return es
}

// queueFitText es a quién pide el issue, en una línea; "" si no pide nada.
func queueFitText(ctx context.Context, i issues.QueueItem) string {
	var parts []string
	if len(i.Needs) > 0 {
		parts = append(parts, textos.RevisionCompararColaPide.T(ctx, strings.Join(i.Needs, ", ")))
	}
	if i.Size > 0 {
		parts = append(parts, textos.RevisionCompararColaTallaTexto.T(ctx, colaPalabra(ctx, issues.SizeLabel(i.Size))))
	}
	if i.Level > 0 {
		parts = append(parts, textos.RevisionCompararColaNivelTexto.T(ctx, colaPalabra(ctx, issues.LevelLabel(i.Level))))
	}
	if len(i.Folders) > 0 {
		parts = append(parts, textos.RevisionCompararColaCarpetasTexto.T(ctx, strings.Join(i.Folders, ", ")))
	}
	return strings.Join(parts, " · ")
}
