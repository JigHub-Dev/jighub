package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
)

// EntryRow es una fila del explorador.
type EntryRow struct {
	Entry
	Href  string
	Chain []vbase.Crumb   // carpeta compactada `a/b/c/`: un tramo por carpeta, cada uno con su enlace (code_navegacion.go)
	Zone  *vbase.ZoneNote // la ruta cae en una zona protegida; nil si no hay dato
}

// CodeVM es el dato de la raíz del árbol y de cualquier carpeta.
type CodeVM struct {
	vbase.Page
	Clone      string // orden para clonar sin cuenta; vacía: no se ofrece (clonar.go)
	Ref        vbase.RefInfo
	L          vbase.CodeLinks
	Path       string
	Rows       []EntryRow
	Readme     string // HTML seguro
	ReadmeName string
	ReadmeHref string
	Parent     string
	Segments   []vbase.Crumb
	Perma      string
	Copias     vbase.CopiasVM   // lo que el menú «Más» deja copiar (code_copiar.go)
	Health     vbase.CodeHealth // estado de las pruebas junto al selector (code_portada.templ)
	Create     vbase.EditAccess // «Crear archivo» (code_edicion.go)
	Zone       *vbase.ZoneNote  // la carpeta que se mira cae en una zona protegida
	Front      *vbase.HomeVM    // la raíz sin README es la portada del proyecto: fila del proyecto y «Acerca de» (inicio.go)
	About      *vbase.AcercaVM  // «Acerca de» de la raíz de otro tronco
	Pag        FolderPage       // qué tramo de las entradas se pinta (code_paginas.go)
}
