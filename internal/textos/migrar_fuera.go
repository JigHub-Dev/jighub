package textos

import "jighub/internal/idioma"

// La pantalla de una migración: lo que la subida del código dejó fuera (web/vistas/vcodigo/migrar.templ).

var (
	MigLeftOutTitle = t("Files left out of the upload", "Archivos que no subieron")
	MigLeftOutIntro = idioma.NuevoPlural("The code upload left %s file out. It’s still in your source repository.", "The code upload left %s files out. They’re still in your source repository.",
		"La subida del código dejó %s archivo fuera. Sigue en tu repositorio de origen.", "La subida del código dejó %s archivos fuera. Siguen en tu repositorio de origen.")
	MigLeftOutFirst = idioma.Nuevo1[int]("Here are the first %d.", "Aquí van los primeros %d.")
	MigLeftOutSee   = idioma.Nuevo1[int]("See the list (%d)", "Ver la lista (%d)")
	MigLeftOutFile  = t("File", "Archivo")
)
