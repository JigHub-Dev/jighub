package ocultos

import (
	"slices"
	"strings"
	"testing"
)

func TestFind(t *testing.T) {
	for _, c := range []struct {
		name, text string
		chars      int
		lines      []int
	}{
		{"texto corriente", "func main() {\n\tprint(\"año ñ €\")\r\n}\f", 0, nil},
		{"marca de orden de bytes al principio", "\uFEFFa", 0, nil},
		{"marca de orden de bytes en medio", "a\uFEFF", 1, []int{1}},
		{"controles de dirección", "a\nif x != \"\u202E \u2066\" {\n", 2, []int{2}},
		{"ancho cero entre letras", "ad\u200Bmin\nus\u200Der", 2, []int{1, 2}},
		{"emoji compuesto y persa", "👨\u200D👩\u200D👧 می\u200Cخواهم", 0, nil},
		{"bandera", "🏴\U000E0067\U000E0062\U000E007F", 0, nil},
		{"etiquetas sueltas", "hola\U000E0069\U000E0067", 2, []int{1}},
		{"selector de ideograma y selector suelto", "葛\U000E0100 a\U000E0101", 1, []int{1}},
		{"relleno hangul y control", "a\u3164b\x1b[0m", 2, []int{1}},
	} {
		f := Find([]byte(c.text))
		if f.Chars != c.chars || !slices.Equal(f.Lines, c.lines) {
			t.Errorf("%s: %d en %v, quería %d en %v", c.name, f.Chars, f.Lines, c.chars, c.lines)
		}
	}
	f := Find([]byte(strings.Repeat("\u200B\n", 12)))
	if f.Chars != 12 || len(f.Lines) != maxListed || !f.More {
		t.Errorf("tope de líneas: %+v", f)
	}
}

func TestMarkHTML(t *testing.T) {
	in := `<span class="hl-s">&#34;a` + "\u202E" + `b&#34;</span>`
	want := `<span class="hl-s">&#34;a<span class="car-oculto" data-u="U+202E" title="Carácter oculto U+202E">` + "\u202E" + `</span>b&#34;</span>`
	if got := MarkHTML(in); got != want {
		t.Errorf("marca:\n%q\n%q", got, want)
	}
	if got := MarkHTML(`<a href="#x` + "\u200B" + `">año</a>`); strings.Contains(got, "car-oculto") {
		t.Errorf("no se toca el interior de una etiqueta: %q", got)
	}
	lines := []string{"a", "b\u200B"}
	got := MarkLines(lines)
	if lines[1] != "b\u200B" || got[0] != "a" || !strings.Contains(got[1], `data-u="U+200B"`) {
		t.Errorf("copia: %q %q", lines, got)
	}
}
