package vcodigo

import (
	"context"
	"html"
	"strconv"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// maxLogNumbered es cuántas líneas de un registro llevan número y enlace propio.
const maxLogNumbered = 5000

// logNumbered es el registro (ya como HTML de logHTML) con cada línea numerada y enlazable (#R12), como en el código. Con el
// registro recortado no se numera: se enseña el final y los números cambiarían con cada trozo que llega. El número va en un
// atributo y lo pinta el CSS: al copiar el registro no sale.
func LogNumbered(out string, cut bool) string {
	return LogNumberedIn(idioma.Con(context.Background(), "es"), out, cut)
}

// LogNumberedIn es LogNumbered con la etiqueta de cada número en el idioma de quien lee.
func LogNumberedIn(ctx context.Context, out string, cut bool) string {
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if cut || len(lines) > maxLogNumbered {
		return out
	}
	var b strings.Builder
	b.Grow(len(out) + len(lines)*110)
	for i, l := range lines {
		n := strconv.Itoa(i + 1)
		b.WriteString(`<span class="reg-l" id="R` + n + `"><a class="reg-n" href="#R` + n + `" data-n="` + n + `" aria-label="` + html.EscapeString(textos.CodigoBuscaLineNumber.T(ctx, i+1)) + `"></a>` + l + "\n</span>")
	}
	return b.String()
}
