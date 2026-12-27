package web

import (
	"context"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Las categorías de fábrica (community.DefaultCategories) se guardan en español: al enseñarlas, la que sigue como venía va
// en el idioma de quien mira.
var factoryCategories = map[string]idioma.Texto{
	"Anuncios": textos.IssuesDCatAnuncios, "Novedades del proyecto. Las abre quien lo mantiene.": textos.IssuesDCatAnunciosAyuda, // idioma: no
	"Preguntas": textos.IssuesDCatPreguntas, "Dudas de uso. Se marca la respuesta que resolvió.": textos.IssuesDCatPreguntasAyuda, // idioma: no
	"Ideas": textos.IssuesDCatIdeas, "Propuestas para pensar antes de escribir código.": textos.IssuesDCatIdeasAyuda, // idioma: no
	"Mostrar y contar": textos.IssuesDCatMostrar, "Lo que hiciste con el proyecto.": textos.IssuesDCatMostrarAyuda, // idioma: no
	"General": textos.IssuesDCatGeneral, "Todo lo demás.": textos.IssuesDCatGeneralAyuda, // idioma: no
	"Encuestas": textos.IssuesDCatEncuestas, "Una pregunta con varias opciones para votar.": textos.IssuesDCatEncuestasAyuda, // idioma: no
}

// categoryText es el nombre o la descripción de una categoría como se enseña; lo que escribió alguien queda como está.
func categoryText(ctx context.Context, s string) string {
	if t, ok := factoryCategories[s]; ok {
		return t.T(ctx)
	}
	return s
}
