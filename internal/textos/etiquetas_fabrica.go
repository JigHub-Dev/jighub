package textos

import (
	"context"
	"strings"

	"jighub/internal/idioma"
)

// Las etiquetas de fábrica (labels.Default) se guardan con su nombre en español: los filtros, las direcciones y la API van con
// él. En pantalla se muestran en el idioma de quien mira. «bug» e «idea» se llaman igual en los dos.
var (
	EtiquetaPrimerCambio = t("good first issue", "buen primer cambio")
	EtiquetaParaAgentes  = t("agent ready", "apto para agentes")
	EtiquetaMejora       = t("enhancement", "mejora")
	EtiquetaDocs         = t("documentation", "documentación")
	EtiquetaPregunta     = t("question", "pregunta")
	EtiquetaUrgente      = t("urgent", "urgente")
	EtiquetaNoSeHace     = t("wontfix", "no se hace")
)

var etiquetasDeFabrica = []idioma.Texto{EtiquetaPrimerCambio, EtiquetaParaAgentes, EtiquetaMejora, EtiquetaDocs, EtiquetaPregunta, EtiquetaUrgente, EtiquetaNoSeHace}

var descripcionesDeFabrica = []idioma.Texto{IssuesDEtqBug, IssuesDEtqMejora, IssuesDEtqDocs, IssuesDEtqPregunta, IssuesDEtqIdea, IssuesDEtqUrgente, IssuesDEtqPrimero, IssuesDEtqAgente, IssuesDEtqNoSeHace}

// DescripcionEtiqueta es como se enseña la descripción guardada: la que sigue como venía de fábrica, en el idioma de ctx.
func DescripcionEtiqueta(ctx context.Context, desc string) string {
	for _, fabrica := range descripcionesDeFabrica {
		if desc == fabrica.En(idioma.ES) {
			return fabrica.T(ctx)
		}
	}
	return desc
}

// NombreEtiqueta es como se enseña la etiqueta guardada como name; cualquiera que no sea de fábrica, tal cual.
func NombreEtiqueta(ctx context.Context, name string) string {
	for _, fabrica := range etiquetasDeFabrica {
		if name == fabrica.En(idioma.ES) {
			return fabrica.T(ctx)
		}
	}
	return name
}

// Lo mismo con los tipos de issue de fábrica, que se guardan como «Error», «Función» y «Tarea».
var (
	TipoError   = t("Bug", "Error")
	TipoFuncion = t("Feature", "Función")
)

var tiposDeFabrica = []idioma.Texto{TipoError, TipoFuncion, ComunTarea}

// NombreTipo es como se enseña el tipo de issue guardado como name; uno propio, tal cual.
func NombreTipo(ctx context.Context, name string) string {
	for _, fabrica := range tiposDeFabrica {
		if name == fabrica.En(idioma.ES) {
			return fabrica.T(ctx)
		}
	}
	return name
}

// NombresBuscados son los nombres guardados con los que casa name escrito en una búsqueda: el nombre en inglés de una de
// fábrica vale también por el guardado. name se queda, por si el proyecto tiene una etiqueta propia que se llama así.
func NombresBuscados(name string) []string {
	for _, fabrica := range etiquetasDeFabrica {
		if strings.EqualFold(name, fabrica.En(idioma.EN)) {
			return []string{name, fabrica.En(idioma.ES)}
		}
	}
	return []string{name}
}

// NombresEtiquetas es la lista de esos nombres como se enseñan, separados por comas.
func NombresEtiquetas(ctx context.Context, names []string) string {
	shown := make([]string, len(names))
	for i, n := range names {
		shown[i] = NombreEtiqueta(ctx, n)
	}
	return strings.Join(shown, ", ")
}
