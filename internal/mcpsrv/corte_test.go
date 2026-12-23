package mcpsrv

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Una respuesta gigante llega por partes: cada una cabe, cierra sus marcas, no rompe el UTF-8 y dice cómo seguir; juntas dan
// todo el texto.
func TestElCorteDeUnaRespuestaGigante(t *testing.T) {
	seal := "0123456789abcdef"
	open, shut := "===== INICIO DEL TEXTO AJENO "+seal+" =====", "===== FIN DEL TEXTO AJENO "+seal+" ====="
	var b strings.Builder
	b.WriteString("Encabezado\n" + open + "\n")
	for i := range 9000 {
		fmt.Fprintf(&b, "  línea %d: añadido con eñes ñññ\n", i)
	}
	b.WriteString(shut + "\nfin")
	full := b.String()
	if got := cutResponse("corto", 0, moreOf(restInput{})); got != "corto" {
		t.Fatalf("lo que cabe va igual: %q", got)
	}
	var joined []string
	from := 0
	for range 20 {
		got := cutResponse(full, from, moreOf(restInput{}))
		if !utf8.ValidString(got) || utf8.RuneCountInString(got) > responseLimit+600 {
			t.Fatalf("parte de %d caracteres desde %d", utf8.RuneCountInString(got), from)
		}
		if strings.Count(got, open) != strings.Count(got, shut) {
			t.Fatalf("marcas sin cerrar desde %d", from)
		}
		for _, l := range strings.Split(got, "\n") {
			if strings.HasPrefix(l, "  línea ") {
				joined = append(joined, l)
			}
		}
		_, rest, more := strings.Cut(got, "response_from=")
		if !more {
			break
		}
		n, err := strconv.Atoi(strings.TrimSuffix(rest, "]"))
		if err != nil || n <= from {
			t.Fatalf("aviso: %q", rest)
		}
		from = n
	}
	if len(joined) != 9000 {
		t.Fatalf("faltan líneas: %d", len(joined))
	}
	// response_from llega de la entrada de la herramienta.
	out := []mcp.Content{&mcp.TextContent{Text: full}}
	capContent(out, reviewInput{restInput: restInput{ResponseFrom: responseLimit}})
	if got := out[0].(*mcp.TextContent).Text; strings.HasPrefix(got, "Encabezado") || !strings.Contains(got, "sello "+seal) {
		t.Fatalf("%.200q", got)
	}
	// Una sola línea enorme se parte, y se dice.
	got := cutResponse(strings.Repeat("ñ", responseLimit*2), 0, moreOf(cursorInput{}))
	if !utf8.ValidString(got) || !strings.Contains(got, "a media línea") || !strings.Contains(got, "con cursor]") {
		t.Fatalf("%q", got[len(got)-200:])
	}
}
