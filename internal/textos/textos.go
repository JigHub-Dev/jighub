// Package textos son los textos de jighub en inglés y en español, juntos: un archivo por zona de la web y, en cada uno, todos
// los nombres empiezan por el de la zona. Nada se traduce por clave ni se busca al pintar: cada texto es un valor de Go, así
// que uno que no existe o al que le falta un idioma no compila. Lo demás lo revisa la prueba del paquete (un segundo, sin base
// de datos): go test ./internal/textos
package textos

import "jighub/internal/idioma"

// Atajos para declarar. Los de datos (idioma.Nuevo1, idioma.Nuevo2, idioma.NuevoPlural) se llaman por su nombre.
var t = idioma.Nuevo

// plantilla es para lo guardado que se traduce al pintarlo (idioma.Plantilla).
var plantilla = idioma.Plantilla
