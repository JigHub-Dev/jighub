package vtrabajo

import (
	"context"
	"github.com/google/uuid"
	"time"

	"jighub/internal/community"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// DiscRow es una discusión en la lista.
type DiscRow struct {
	Number      int32
	Title       string
	Href        string
	Category    string
	Author      string
	AuthorAgent bool
	AuthorID    *uuid.UUID // la cuenta que la abrió, si se sabe
	Comments    int
	Answered    bool
	Closed      bool
	Locked      bool
	Pinned      bool
	Hidden      bool
	Question    bool
	Votes       int
	Poll        bool
	Issue       int // número del issue en que se convirtió; 0 si no
	At          time.Time
	Labels      []labels.Label
	Reason      string // motivo de cierre como se lee; "" abierta o sin motivo
	Snippet     string // al buscar: el trozo del texto o de una respuesta que coincide
	Unseen      int    // comentarios nuevos desde tu última visita
}

// closeReasons son los motivos de cierre como van en los formularios y en la dirección, en el orden en que se ofrecen.
var CloseReasons = []struct{ Slug, Code string }{
	{"resuelta", community.CloseResolved},
	{"desactualizada", community.CloseOutdated},
	{"duplicada", community.CloseDuplicate},
}

// CloseReasonText es el motivo de cierre como se lee en el idioma de quien mira; "" si no es uno de los tres.
func CloseReasonText(ctx context.Context, code string) string {
	switch code {
	case community.CloseResolved:
		return textos.IssuesDDiscResuelta.T(ctx)
	case community.CloseOutdated:
		return textos.IssuesDDiscDesactualizada.T(ctx)
	case community.CloseDuplicate:
		return textos.IssuesDDiscDuplicada.T(ctx)
	}
	return ""
}

// closeOption es un motivo como se ofrece al cerrar: la duplicada pide además de cuál.
func closeOption(ctx context.Context, code string) string {
	if code == community.CloseDuplicate {
		return textos.IssuesDDiscDuplicadaDeSel.T(ctx)
	}
	return CloseReasonText(ctx, code)
}

// discVisibility es la visibilidad de un proyecto de destino en palabras.
func discVisibility(ctx context.Context, v string) string {
	switch v {
	case "public":
		return textos.IssuesDDiscPublico.T(ctx)
	case "private":
		return textos.IssuesDDiscPrivado.T(ctx)
	}
	return v
}

// DiscussionsVM es la lista de discusiones de un proyecto.
type DiscussionsVM struct {
	vbase.Page
	Ref         vbase.ProjectRef
	Cats        []vbase.CatVM
	Active      string
	State       string
	Text        string
	Rows        []DiscRow
	Total       int
	Prev, Next  string
	LoggedIn    bool
	CanModerate bool
	CanSettings bool
	HasUnseen   bool                // alguna discusión ya visitada tiene comentarios nuevos
	Sort        string              // "" (recientes) o "votos"
	FeedHref    string              // feed Atom; solo proyectos públicos
	AgentFilter vbase.AgentFilterVM // chip «Ocultar agentes»: oculta las discusiones de autores agentes (agentes_filtro.go)
	Label       string              // etiqueta por la que se filtra; "" todas
	AllLabels   []labels.Label
	Reason      string // motivo de cierre por el que se filtra, como va en la dirección; "" todos
	Answer      string // «sin» o «con» respuesta aceptada (solo preguntas); "" todas
	Questions   bool   // el proyecto tiene alguna categoría de preguntas
	Author      string // solo las que abrió esa cuenta; "" todas
	Me          string // quien mira, para «Mías»; "" sin sesión
	FollowsCat  bool   // quien mira sigue la categoría activa (discusiones_temas.go)
	FollowsTag  bool   // y la etiqueta por la que filtra
	Problem     string // por qué no se pudo buscar con lo escrito (discusiones_filtros.go)
	Saved       vbase.SavedSearchesVM
}

// withLabel es la misma lista filtrando por la etiqueta name ("" la quita), para armar sus enlaces.
func (vm DiscussionsVM) withLabel(name string) DiscussionsVM {
	vm.Label = name
	return vm
}

// DiscussionFormVM es el formulario de una discusión nueva.
type DiscussionFormVM struct {
	vbase.Page
	Ref      vbase.ProjectRef
	Cats     []vbase.CatVM
	Selected string
	Title    string
	Body     string
	Options  string // opciones de la encuesta, una por línea
	Closes   string // fecha de cierre de la encuesta, como la manda el campo
	Multiple bool   // la encuesta admite varias respuestas
	Alert    string // por qué no se abrió
	// Plantillas por categoría (discusiones_plantillas.go).
	Templates       []community.DiscussionTemplate
	TemplatePath    string           // de dónde viene el texto, si es una plantilla sin tocar
	TemplateFrom    string           // «org/perfil» si esa plantilla es la de la organización
	TemplateNotice  string           // por qué no se cambió el texto
	TemplateOffered string           // la plantilla de la categoría, cuando el texto ya tenía otra cosa
	Warnings        []issues.Warning // plantillas que no valen; solo para quien modera
	Welcome         *vbase.Welcome   // saludo del proyecto a quien todavía no escribió aquí (saludo.go)
}
