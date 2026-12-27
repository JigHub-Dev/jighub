package vbase

import "github.com/a-h/templ"

// HomeVM es el dato de Inicio.
type HomeVM struct {
	Page
	Social     *SocialVM
	Health     CodeHealth
	Acerca     *AcercaVM
	Home       *HomeExtra
	Readme     string        // HTML seguro; vacío si no hay README
	Index      []HomeHeading // solo si el README es largo
	EditHref   string        // «Editar», para quien puede
	Write      string        // «Añade un README», para quien puede y el proyecto no tiene
	ReadmeHref string        // el archivo, por si el README no se puede pintar
	Image      string        // la imagen propia del proyecto, para la cabecera; vacía si no subieron ninguna
	Talk       []HomeTalk    // discusiones fijadas y anuncios recientes (inicio_discusiones.go)
	Clone      string        // orden para clonar sin cuenta; vacía: no se ofrece (clonar.go)

	Row         *DocsRow        // la fila de documentos; nil: solo hay README
	Panel       templ.Component // el documento elegido; nil sin fila
	NewPageHref string          // «Nueva página» cuando no hay fila
}

// DocTab es un documento de la fila.
type DocTab struct {
	Label, Href string
	Current     bool
}

// DocsRow es la fila de documentos: Tabs a la vista, More bajo «Más» y All las dos juntas.
type DocsRow struct {
	All, Tabs, More []DocTab
	Files           []string // rutas de los que son archivos, para reescribir sus enlaces
	NewHref         string   // «Nueva página»; vacío: no puede
	AllHref         string   // todas las páginas de la wiki; vacío: la sección está apagada
}

// DocPanel es un documento de la fila tal como se lee.
type DocPanel struct {
	Path, Title, Label string // dirección, título de la pestaña del navegador y nombre
	Body               string // HTML seguro; vacío si no se pudo pintar
	FileHref           string
	Index              []HomeHeading
	EditHref           string
	HistoryHref        string
}

// HomeHeading es una entrada del índice del README.
type HomeHeading struct {
	ID, Text string
	Level    int // sangría en el índice de un archivo (code_indice.go)
}
