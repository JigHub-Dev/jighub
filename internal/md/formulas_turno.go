package md

// Las fórmulas son lo más caro que pinta un proceso pintor (hasta maxTexTime cada documento): el pintor no deja que los
// textos que las llevan ocupen todos sus procesos. Aquí se dice cuáles son las operaciones que las pintan (los demás
// motores, el de los cuadernos entre ellos, las dejan como texto) y en qué textos puede haberlas.

import (
	"bytes"
	"unicode/utf8"

	"jighub/internal/pintor"
)

func init() {
	for _, op := range []string{"md.rich", "md.readme", "md.readme.html"} {
		pintor.Formulas(op, mayHaveFormulas)
	}
}

// mayHaveFormulas dice si el analizador puede dibujar alguna fórmula en src, con sus mismas reglas (inlineMath, isFence,
// langName) y sin analizar el documento. No sabe qué va dentro de código: ahí puede decir que sí de más, nunca que no.
func mayHaveFormulas(src []byte) bool {
	opened := -1 // dónde empieza lo que sigue al último renglón que puede abrir un bloque `$$`
	for at := 0; at < len(src); {
		end := len(src)
		if i := bytes.IndexByte(src[at:], '\n'); i >= 0 {
			end = at + i
		}
		line := src[at:end]
		if opened >= 0 && at-opened <= maxTex+1024 && isFence(bytes.TrimLeft(line, " \t>")) {
			return true
		}
		if opensMathBlock(line) {
			opened = end + 1
		}
		if fenceLang(line) == "math" {
			return true
		}
		for i := 0; ; i++ {
			next := bytes.IndexByte(line[i:], '$')
			if next < 0 {
				break
			}
			i += next
			before, size := utf8.DecodeLastRune(src[:at+i])
			if size == 0 {
				before = '\n' // como el analizador al principio de un texto
			}
			if _, _, width := inlineMath(line[i:], before); width > 0 {
				return true
			}
		}
		at = end + 1
	}
	return false
}

// opensMathBlock dice si el renglón puede ser el `$$` que abre un bloque, solo o tras las marcas de una cita, lista o nota.
func opensMathBlock(line []byte) bool {
	line = bytes.TrimSpace(line)
	return bytes.HasSuffix(line, []byte("$$")) && (len(line) == 2 || bytes.IndexByte([]byte(" \t>:"), line[len(line)-3]) >= 0)
}

// fenceLang es el lenguaje de la valla que abre el renglón, si abre alguna.
func fenceLang(line []byte) string {
	at := -1
	for _, fence := range []string{"```", "~~~"} {
		if i := bytes.Index(line, []byte(fence)); i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	if at < 0 {
		return ""
	}
	return langName(bytes.TrimLeft(line[at:], string(line[at])))
}
