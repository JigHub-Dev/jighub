package issues

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
)

var shellPlain = regexp.MustCompile(`^[\p{L}0-9._/-]+$`)

// shellWord entrecomilla s para pegarlo en una terminal: el título de un issue lo escribe cualquiera.
func shellWord(s string) string {
	if shellPlain.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// briefLanguage es ctx si dice en qué idioma lee quien va a recibir el encargo; si no, español, como el resto de lo que va a la
// API.
func briefLanguage(ctx context.Context) context.Context {
	if _, ok := idioma.DeLaPeticion(ctx); ok {
		return ctx
	}
	return textos.IssuesEEspanol()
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
// `pruebas` (jigd.QuienPrueba) decide qué se le dice sobre cuándo se cierra. Va en el idioma de ctx (briefLanguage).
func Brief(ctx context.Context, agent, jigProject, url string, i Issue, raw string, pruebas jigd.Pruebas) Encargo {
	ctx = briefLanguage(ctx)
	title, hiddenTitle := VisibleLine(i.Title)
	author, hiddenAuthor := VisibleLine(i.Author.Name)
	agent, hiddenAgent := VisibleLine(agent) // va en las instrucciones: ni letras de relleno invisibles ni saltos
	project := url                           // la de la ficha sin «/issues/N»
	if k := strings.LastIndex(url, "/issues/"); k >= 0 {
		project = url[:k]
	}
	body, hiddenBody, ok := VisibleText(ctx, raw, project)
	if !ok {
		body = textos.EncargoSinDescripcion.T(ctx, url)
	}
	data := textos.EncargoDatos.T(ctx, author, title)
	hiddenType := false
	if i.Type != "" {
		var kind string
		kind, hiddenType = VisibleLine(i.Type)
		data += "\n" + textos.EncargoTipo.T(ctx, kind)
	}
	if body != "" {
		data += "\n\n" + body
	}
	var b strings.Builder
	b.WriteString(textos.EncargoEres.T(ctx, agent, i.Number, jigProject) + "\n\n")
	fmt.Fprintf(&b, "export JIG_AGENT=%s\n", shellWord(agent))
	fmt.Fprintf(&b, "jig start %s --project %s\n\n", shellWord(fmt.Sprintf("issue #%d", i.Number)), shellWord(jigProject))
	b.WriteString(textos.EncargoCarpeta.T(ctx) + "\n\n")
	fmt.Fprintf(&b, "jig land \"%s\"\njig release\n\n", textos.EncargoMotivo.T(ctx, i.Number))
	cuando := textos.EncargoEnlaza.T(ctx)
	switch pruebas {
	case jigd.PruebasSolas:
		cuando = textos.EncargoCierraVerde.T(ctx)
	case jigd.PruebasAlConectar:
		cuando = textos.EncargoCierraVerde.T(ctx) + ". " + strings.TrimSuffix(textos.EntregaEProbaraAlConectar.T(ctx), ".")
	case jigd.PruebasAMano, jigd.PruebasNadie:
		cuando = textos.EncargoCierraTronco.T(ctx)
	}
	b.WriteString(textos.EncargoFicha.T(ctx, cuando, url) + "\n\n")
	b.WriteString(EnvelopeIn(ctx, data))
	return Encargo{Text: b.String(), HiddenBody: hiddenBody, HiddenOther: hiddenTitle || hiddenAuthor || hiddenAgent || hiddenType}
}
