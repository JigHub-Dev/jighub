package diseno

import "embed"

//go:embed ejemplos
var exampleFiles embed.FS

// Example es un diseño completo de partida para quien escribe su HTML y su CSS.
type Example struct {
	ID, Name, Detail, HTML, CSS string
}

// Examples son los tres ejemplos, muy distintos entre sí.
func Examples() []Example {
	out := []Example{
		{ID: "revista", Name: "Revista", Detail: "Un titular enorme, serifa y columnas, como una portada."},                      // idioma: no
		{ID: "anuario", Name: "Anuario", Detail: "El año entero arriba, a todo lo ancho, y el trabajo como un índice numerado."}, // idioma: no
		{ID: "cartel", Name: "Cartel", Detail: "Bloques de color planos y letra muy grande."},                                    // idioma: no
	}
	for i := range out {
		h, _ := exampleFiles.ReadFile("ejemplos/" + out[i].ID + ".html")
		c, _ := exampleFiles.ReadFile("ejemplos/" + out[i].ID + ".css")
		out[i].HTML, out[i].CSS = string(h), string(c)
	}
	return out
}
