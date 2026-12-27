package vbase

import (
	"context"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/textos"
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

func (vm MySubsVM) totalLine(ctx context.Context) string {
	return textos.EnjambreAccesoSubEnLista.T(ctx, vm.Total)
}

func (vm MySubsVM) hiddenLine(ctx context.Context) string {
	return textos.EnjambreAccesoSubOcultas.T(ctx, vm.Hidden)
}

// mySubReasons son los motivos, en el orden del filtro.
var MySubReasons = []struct {
	Key   string
	Label idioma.Texto
}{
	{conv.ReasonManual, textos.EnjambreAccesoSubAMano},
	{conv.ReasonAuthor, textos.EnjambreAccesoSubLoAbriste},
	{conv.ReasonComment, textos.EnjambreAccesoSubComentaste},
	{conv.ReasonAssigned, textos.EnjambreAccesoSubTeAsignaron},
	{conv.ReasonMention, textos.EnjambreAccesoSubTeMencionaron},
}
