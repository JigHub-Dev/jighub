// Package highlight resalta código en el servidor con chroma y entrega el HTML de cada línea por separado, con clases
// cortas con prefijo (`hl-k`, `hl-s`, `hl-c1`...) en vez de estilos en línea: la CSP de jighub no permite `style=` y los colores salen de los
// tokens del sistema de diseño (web/src/css/codigo.css), así que claro y oscuro salen del mismo HTML.
package highlight

import (
	"context"
	"html"
	"strings"
	"time"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"

	"jighub/internal/pintor"
	"jighub/internal/tope"
)

// ClassPrefix separa las clases del resaltado de las de la web: sin él, las de chroma («sr», «dl», «c», «g», «no»...) coinciden
// con clases propias que esconden o recolocan lo que marcan, y ese código no se ve.
const ClassPrefix = "hl-"

// MaxBytes es el tope de tamaño para resaltar; por encima de él las líneas salen sin colorear (solo escapadas).
const MaxBytes = 512 << 10

// Topes del resaltado de contenido ajeno: algunas expresiones regulares de los lexers retroceden sin fin con ciertas entradas.
const (
	// maxTime es lo que se espera a un resaltado; pasado, las líneas salen sin colorear.
	maxTime = time.Second
	// maxBlockTime es el plazo de un bloque de código de markdown, que llega sin el contexto de la petición: hueco y color.
	maxBlockTime = 500 * time.Millisecond
	// maxAnalyse es cuánto del principio se mira para adivinar el lenguaje por el contenido.
	maxAnalyse = 4 << 10
	// maxLangName es lo que puede medir un nombre de lenguaje; con uno más largo el texto sale sin colorear.
	maxLangName = 40
)

// slots limita cuántos resaltados hay a la vez, incluidos los que ya nadie espera y aún no llegaron a un punto donde parar.
var slots = tope.New(tope.Half(), max(tope.Half()/2, 1), 2*time.Second)

// Result es el archivo resaltado: una cadena de HTML seguro por línea (sin salto de línea al final).
type Result struct {
	Lines []string
	Lang  string // nombre del lenguaje como se muestra (Etiqueta), vacío si no hubo
	Plain bool   // true si no se resaltó (muy grande o sin lenguaje)
	Busy  bool   // no se resaltó porque no había hueco: otra vez puede salir de color
	Slow  bool   // no se resaltó porque no dio tiempo: se recuerda SlowKept y se vuelve a intentar
}

// Degraded dice que este resultado no se debe guardar para otras veces.
func (r Result) Degraded() bool { return r.Busy }

// SlowKept es lo que se guarda algo que salió sin color por tiempo: el tiempo depende también de la máquina.
const SlowKept = time.Hour

// Lasts es cuánto se puede guardar; 0, sin plazo.
func (r Result) Lasts() time.Duration {
	if r.Slow {
		return SlowKept
	}
	return 0
}

// Normalize unifica saltos de línea y quita el último, igual que lo hace la vista de archivo antes de contar líneas.
func Normalize(src []byte) string {
	t := strings.ReplaceAll(string(src), "\r\n", "\n")
	t = strings.ReplaceAll(t, "\r", "\n")
	return strings.TrimSuffix(t, "\n")
}

// linesHere es Lines en este proceso (ver aparte.go).
func linesHere(ctx context.Context, name string, src []byte) Result {
	text := Normalize(src)
	raw := strings.Split(text, "\n")
	if len(src) > MaxBytes {
		return Result{Lines: escapeAll(raw), Plain: true}
	}
	lexer := lexerPorNombre(name)
	if lexer == nil {
		lexer = lexerPorShebang(text)
	}
	if lexer == nil {
		lexer = lexers.Analyse(text[:min(len(text), maxAnalyse)])
	}
	return render(ctx, lexer, raw, text)
}

// findLexer busca en chroma el lexer de un nombre de lenguaje; es variable para que las pruebas vean qué le llega.
var findLexer = func(lang string) chroma.Lexer {
	if l := lexers.Get(lang); l != nil {
		return l
	}
	return lexers.Match("x." + lang)
}

// lexerPorLenguaje es el único paso a chroma de un nombre de lenguaje escrito por otra persona (un cuaderno, un bloque de
// markdown). Lo que chroma no conoce lo compara con los patrones de todos los lexers, con coste cuadrático en su largo.
func lexerPorLenguaje(lang string) chroma.Lexer {
	if lang == "" || len(lang) > maxLangName {
		return nil
	}
	return findLexer(lang)
}

// linesLangHere es LinesLang en este proceso (ver aparte.go).
func linesLangHere(ctx context.Context, lang string, src []byte) Result {
	text := Normalize(src)
	raw := strings.Split(text, "\n")
	if len(src) > MaxBytes {
		return Result{Lines: escapeAll(raw), Plain: true}
	}
	return render(ctx, lexerPorLenguaje(lang), raw, text)
}

func render(ctx context.Context, lexer chroma.Lexer, raw []string, text string) Result {
	if lexer == nil {
		return Result{Lines: escapeAll(raw), Plain: true}
	}
	return tokenise(ctx, lexer, text, raw)
}

// tokenise resalta text con el lexer dado, con tope de tiempo y de resaltados a la vez; si no llega, las líneas salen escapadas.
func tokenise(ctx context.Context, lexer chroma.Lexer, text string, raw []string) Result {
	release, ok := slots.Acquire(ctx)
	if !ok {
		return Result{Lines: escapeAll(raw), Plain: true, Busy: true}
	}
	// El resaltado corre aparte: un solo paso del lexer puede tardar mucho más que el tope y no se puede interrumpir. El hueco
	// se suelta cuando de verdad termina.
	deadline := time.Now().Add(maxTime)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	done := make(chan Result, 1)
	go func() {
		defer release()
		var res Result
		defer func() {
			if recover() != nil {
				res = Result{}
			}
			done <- res
		}()
		res = colour(lexer, text, raw, deadline)
	}()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case res := <-done:
		if res.Lines != nil {
			return res
		}
	case <-timer.C:
		pintor.Abandoned()
	}
	// Sin líneas: o no dio tiempo o el lexer no puede con este texto, que no cambia.
	return Result{Lines: escapeAll(raw), Plain: true, Slow: !time.Now().Before(deadline)}
}

// colour devuelve una cadena de HTML por línea, o un Result vacío si pasa de deadline o el lexer falla.
func colour(lexer chroma.Lexer, text string, raw []string, deadline time.Time) Result {
	lexer = chroma.Coalesce(lexer)
	it, err := lexer.Tokenise(nil, text)
	if err != nil {
		return Result{}
	}
	out := make([]string, 0, len(raw))
	var cur strings.Builder
	for n, tok := 0, it(); tok != chroma.EOF; n, tok = n+1, it() {
		if n%64 == 0 && time.Now().After(deadline) {
			return Result{}
		}
		cls := class(tok.Type)
		parts := strings.Split(tok.Value, "\n")
		for i, p := range parts {
			if i > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
			if p == "" {
				continue
			}
			if cls == "" {
				cur.WriteString(html.EscapeString(p))
			} else {
				cur.WriteString(`<span class="` + cls + `">`)
				cur.WriteString(html.EscapeString(p))
				cur.WriteString(`</span>`)
			}
		}
	}
	out = append(out, cur.String())
	// Algunos lexers añaden un salto final; el número de líneas debe ser el del archivo.
	for len(out) > len(raw) && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	for len(out) < len(raw) {
		out = append(out, "")
	}
	return Result{Lines: out, Lang: Etiqueta(lexer.Config().Name)}
}

func escapeAll(raw []string) []string {
	out := make([]string, len(raw))
	for i, l := range raw {
		out[i] = html.EscapeString(l)
	}
	return out
}

// class devuelve la clase de un tipo de token, o "" si no se colorea (texto y espacios).
func class(t chroma.TokenType) string {
	if c := shortClass(t); c != "" {
		return ClassPrefix + c
	}
	return ""
}

// shortClass es el nombre que chroma da al tipo de token.
func shortClass(t chroma.TokenType) string {
	switch t {
	case chroma.Text, chroma.TextWhitespace, chroma.None, chroma.Other:
		return ""
	}
	if c, ok := chroma.StandardTypes[t]; ok && c != "" && c != "w" {
		return c
	}
	if c, ok := chroma.StandardTypes[t.SubCategory()]; ok && c != "" {
		return c
	}
	if c, ok := chroma.StandardTypes[t.Category()]; ok && c != "" {
		return c
	}
	return ""
}

// ByLanguage resalta src con el lenguaje que se nombra en un bloque de código de markdown («go», «js», «yaml»…). Si el
// nombre no se conoce o el texto es demasiado grande, las líneas salen sin colorear, solo escapadas.
func ByLanguage(lang string, src []byte) Result {
	text := Normalize(src)
	raw := strings.Split(text, "\n")
	if len(src) > MaxBytes {
		return Result{Lines: escapeAll(raw), Plain: true}
	}
	lexer := lexerPorLenguaje(lang)
	if lexer == nil {
		return Result{Lines: escapeAll(raw), Plain: true}
	}
	ctx, cancel := context.WithTimeout(context.Background(), maxBlockTime)
	defer cancel()
	return tokenise(ctx, lexer, text, raw)
}
