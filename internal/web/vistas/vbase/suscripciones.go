package vbase

import (
	"fmt"
	"jighub/internal/conv"
	"time"
)

// MySubsVM es el dato de la pantalla.
type MySubsVM struct {
	Page                   Page
	Rows                   []MySubRow
	Projects               []string // org/proyecto de lo que puede leer, para filtrar
	Project, State, Reason string
	Total, PageNum         int
	Prev, Next             string
	Back                   string // esta misma vista, para volver tras un envío
	Hidden                 int    // filas de proyectos que ahora no puede leer
	CanClean               bool
	Topics                 []MySubTopic // categorías y etiquetas de discusión que sigue
}

// MySubTopic es una categoría o una etiqueta de discusiones que la persona sigue.
type MySubTopic struct {
	Value, What, Href, Project, Missing string
}

// MySubRow es una fila.
type MySubRow struct {
	Value                                              string
	What, Title, Href, Project, State, Reason, Missing string
	At                                                 time.Time
}

func (vm MySubsVM) filtered() bool { return vm.Project != "" || vm.State != "" || vm.Reason != "" }

func (vm MySubsVM) totalLine() string {
	if vm.Total == 1 {
		return "1 en la lista"
	}
	return fmt.Sprintf("%d en la lista", vm.Total)
}

func (vm MySubsVM) hiddenLine() string {
	if vm.Hidden == 1 {
		return "Hay 1 suscripción en un proyecto que ahora no puedes leer."
	}
	return fmt.Sprintf("Hay %d suscripciones en proyectos que ahora no puedes leer.", vm.Hidden)
}

// mySubReasons son los motivos, en el orden del filtro.
var MySubReasons = []struct{ Key, Label string }{
	{conv.ReasonManual, "A mano"},
	{conv.ReasonAuthor, "Lo abriste"},
	{conv.ReasonComment, "Comentaste"},
	{conv.ReasonAssigned, "Te lo asignaron"},
	{conv.ReasonMention, "Te mencionaron"},
}
