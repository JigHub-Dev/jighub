package vcomunidad

import (
	"jighub/internal/community"
	"jighub/internal/web/vistas/vbase"
)

// ProfileListsVM es el índice de listas: /u/{handle}/listas y /orgs/{org}/listas.
type ProfileListsVM struct {
	vbase.Page
	OwnerName string
	Home      string // el perfil
	Base      string // este índice
	Org       bool
	Manage    bool
	Rows      []vbase.ListRowVM
	CanCreate bool
}

// ListItemVM es un proyecto de una lista, con lo necesario para moverlo y quitarlo.
type ListItemVM struct {
	ID    string
	Title string
	Href  string
	First bool // no sube más
	Last  bool // no baja más
}

// ProfileListVM es una lista: /u/{handle}/listas/{slug} y /orgs/{org}/listas/{slug}.
type ProfileListVM struct {
	vbase.Page
	OwnerName string
	Home      string
	Base      string // el índice de listas
	Org       bool
	List      community.ProjectList
	Manage    bool
	Cards     []vbase.CardVM
	Items     []ListItemVM      // solo para quien administra
	Options   []vbase.PinOption // lo que se puede añadir: destacados de la cuenta o proyectos públicos de la organización
	Action    string
	Hidden    int // proyectos de la lista que no se muestran, solo se dice a quien administra
	Available int // cuántos podrían añadirse en total (para explicar un selector vacío)
	AtMax     bool
}
