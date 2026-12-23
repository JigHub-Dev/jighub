package vbase

// GuideVM es la guía de contribución del proyecto lista para mostrarse.
type GuideVM struct {
	Path     string // ruta en el tronco, con sus mayúsculas
	Href     string // la página de comunidad que la muestra entera
	HTML     string // markdown ya convertido a HTML seguro
	FileHref string // el archivo en el código
	From     string // org/perfil si la guía se hereda del proyecto `perfil` de la organización; vacío si es propia
	FromHref string

	Src *ProjectRef `json:"-"` // el proyecto que tiene el archivo, si no es este
}
