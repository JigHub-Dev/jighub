package issues

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"jighub/internal/jigd"
)

var shellPlain = regexp.MustCompile(`^[\p{L}0-9._/-]+$`)

// shellWord entrecomilla s para pegarlo en una terminal: el título de un issue lo escribe cualquiera.
func shellWord(s string) string {
	if shellPlain.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Encargo es el texto que se pega a un agente y lo que hay que avisar a quien lo copia.
type Encargo struct {
	Text        string
	HiddenBody  bool // se quitó texto oculto de la descripción
	HiddenOther bool // se quitó texto oculto del título, del nombre del autor o del agente
}

// Brief es el encargo que una persona pega a un agente: qué issue, cómo tomarlo con jig y cómo cerrarlo. Se basta solo (no
// pide token ni acceso a jighub). Las instrucciones no llevan nada escrito por otra persona: el título, el autor y la
// descripción van al final, entre marcas con un sello, como datos y solo con lo que la ficha enseña (Envelope y VisibleText).
// raw es el markdown de la descripción. Si no se puede pintar, va solo el enlace al issue y se dice.
// `pruebas` (jigd.QuienPrueba) decide qué se le dice sobre cuándo se cierra.
func Brief(ctx context.Context, agent, jigProject, url string, i Issue, raw string, pruebas jigd.Pruebas) Encargo {
	title, hiddenTitle := VisibleLine(i.Title)
	author, hiddenAuthor := VisibleLine(i.Author.Name)
	agent, hiddenAgent := VisibleLine(agent) // va en las instrucciones: ni letras de relleno invisibles ni saltos
	project := url                           // la de la ficha sin «/issues/N»
	if k := strings.LastIndex(url, "/issues/"); k >= 0 {
		project = url[:k]
	}
	body, hiddenBody, ok := VisibleText(ctx, raw, project)
	if !ok {
		body = "(La descripción no va aquí porque no se pudo pintar. Léela en " + url + ")"
	}
	data := "Autor: " + author + "\nTítulo: " + title
	hiddenType := false
	if i.Type != "" {
		var kind string
		kind, hiddenType = VisibleLine(i.Type)
		data += "\nTipo: " + kind
	}
	if body != "" {
		data += "\n\n" + body
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Eres el agente %s y tienes asignado el issue #%d del proyecto %s. El proyecto usa jig, no git.\n\n", agent, i.Number, jigProject)
	fmt.Fprintf(&b, "export JIG_AGENT=%s\n", shellWord(agent))
	fmt.Fprintf(&b, "jig start %s --project %s\n\n", shellWord(fmt.Sprintf("issue #%d", i.Number)), shellWord(jigProject))
	b.WriteString("La primera línea de la salida es tu carpeta: trabaja solo ahí. Cuando esté hecho:\n\n")
	fmt.Fprintf(&b, "jig land \"qué hiciste, fixes #%d\"\njig release\n\n", i.Number)
	cuando := "Ese fixes enlaza tu cambio con el issue"
	switch pruebas {
	case jigd.PruebasSolas:
		cuando = "El issue se cierra solo cuando ese cambio entra en @verde"
	case jigd.PruebasAlConectar:
		cuando = "El issue se cierra solo cuando ese cambio entra en @verde. " + strings.TrimSuffix(jigd.ProbaraAlConectar, ".")
	case jigd.PruebasAMano, jigd.PruebasNadie:
		cuando = "El issue se cierra solo cuando ese cambio entra en el tronco"
	}
	fmt.Fprintf(&b, "%s. Ficha: %s\n\n", cuando, url)
	b.WriteString(Envelope(data))
	return Encargo{Text: b.String(), HiddenBody: hiddenBody, HiddenOther: hiddenTitle || hiddenAuthor || hiddenAgent || hiddenType}
}
