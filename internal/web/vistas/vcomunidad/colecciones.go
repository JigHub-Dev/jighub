package vcomunidad

import (
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// OwnerOpt es un lugar donde alguien puede crear colecciones.
type OwnerOpt struct{ Value, Label string }

// CollectionsVM es la lista de colecciones.
type CollectionsVM struct {
	vbase.Page
	Rows      []vbase.CollectionVM
	CanCreate bool
	Unread    bool // no se pudieron leer: una lista vacía no dice que no haya
}

// CollectionPageVM es una colección con sus proyectos.
type CollectionPageVM struct {
	vbase.Page
	C        vbase.CollectionVM
	Cards    []vbase.CardVM
	Hidden   int // proyectos guardados que hoy no se muestran
	CanEdit  bool
	EditHref string
	Unread   bool // no se pudieron leer sus proyectos
}

// CollectionFormVM es el formulario de crear o editar una colección.
type CollectionFormVM struct {
	vbase.Page
	Edit        bool
	Slug        string
	Title       string
	Description string
	Where       string
	Owners      []OwnerOpt
	Projects    string
	Errors      []ui.FormError
	Action      string
	Back        string
}
