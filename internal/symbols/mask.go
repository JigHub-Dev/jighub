package symbols

import "strings"

// maskCfg dice qué es comentario y qué es cadena en una familia de lenguajes.
type maskCfg struct {
	line     []string    // comentarios hasta fin de línea ("//", "#")
	block    [][2]string // comentarios de bloque ({"/*", "*/"})
	nest     bool        // los comentarios de bloque se anidan (Rust, Kotlin, Swift)
	quotes   string      // delimitadores de cadena que terminan en la misma línea (`"'`)
	multi    string      // delimitadores de cadena que pueden ocupar varias líneas (la comilla invertida de JS)
	triple   bool        // `"""` y `'''` abren cadenas de varias líneas (Python, Kotlin, Swift, Java)
	dqMulti  bool        // las comillas dobles pueden ocupar varias líneas (Rust)
	rust     bool        // `'a` es un lifetime y `r#"…"#` una cadena cruda
	hashWord bool        // `#` solo es comentario al principio de palabra (shell: `$#` y `${#x}` no lo son)
	verbatim bool        // `@"…"` es una cadena literal de varias líneas donde la comilla se escribe doble (C#)
}

// mask devuelve src con los comentarios y las cadenas reemplazados por espacios (los saltos de línea se conservan), así que
// las posiciones coinciden con las del original. Los extractores corren sobre el texto enmascarado para no hallar
// declaraciones dentro de comentarios ni de cadenas.
func mask(src string, c maskCfg) string {
	b := []byte(src)
	out := make([]byte, len(b))
	copy(out, b)
	blank := func(from, to int) {
		for k := from; k < to && k < len(out); k++ {
			if out[k] != '\n' {
				out[k] = ' '
			}
		}
	}
	n := len(b)
	has := func(i int, s string) bool { return s != "" && i+len(s) <= n && string(b[i:i+len(s)]) == s }
	i := 0
	for i < n {
		ch := b[i]
		// comentarios de línea
		matched := false
		for _, lc := range c.line {
			if has(i, lc) {
				if c.hashWord && lc == "#" && i > 0 {
					p := b[i-1]
					if p != ' ' && p != '\t' && p != ';' && p != '\n' && p != '(' && p != '|' && p != '&' {
						continue
					}
				}
				j := i
				for j < n && b[j] != '\n' {
					j++
				}
				blank(i, j)
				i = j
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		// comentarios de bloque
		for _, bc := range c.block {
			if has(i, bc[0]) {
				j := i + len(bc[0])
				depth := 1
				for j < n && depth > 0 {
					switch {
					case c.nest && has(j, bc[0]):
						depth++
						j += len(bc[0])
					case has(j, bc[1]):
						depth--
						j += len(bc[1])
					default:
						j++
					}
				}
				blank(i, j)
				i = j
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		// Rust: cadenas crudas r"…", r#"…"# y br"…"
		if c.rust && (ch == 'r' || (ch == 'b' && i+1 < n && b[i+1] == 'r')) && (i == 0 || !isWordByte(b[i-1])) {
			j := i + 1
			if ch == 'b' {
				j++
			}
			h := 0
			for j < n && b[j] == '#' {
				h++
				j++
			}
			if j < n && b[j] == '"' {
				end := "\"" + strings.Repeat("#", h)
				k := strings.Index(src[j+1:], end)
				if k < 0 {
					blank(i, n)
					i = n
				} else {
					blank(i, j+1+k+len(end))
					i = j + 1 + k + len(end)
				}
				continue
			}
		}
		// C#: @"…", $@"…" y @$"…". No hay escapes con `\` y `""` es una comilla.
		if c.verbatim && ch == '"' && (i > 0 && b[i-1] == '@' || i > 1 && b[i-1] == '$' && b[i-2] == '@') {
			j := i + 1
			for j < n {
				if b[j] == '"' {
					if j+1 < n && b[j+1] == '"' {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			blank(i, j)
			i = j
			continue
		}
		// cadenas de tres comillas
		if c.triple && (ch == '"' || ch == '\'') && has(i, string([]byte{ch, ch, ch})) {
			q := string([]byte{ch, ch, ch})
			k := strings.Index(src[i+3:], q)
			end := n
			if k >= 0 {
				end = i + 3 + k + 3
			}
			blank(i, end)
			i = end
			continue
		}
		// Rust: 'a es un lifetime; 'x' y '\n' son caracteres
		if c.rust && ch == '\'' {
			if i+2 < n && b[i+1] != '\\' && b[i+2] == '\'' {
				blank(i, i+3)
				i += 3
				continue
			}
			if i+1 < n && b[i+1] == '\\' {
				j := i + 2
				for j < n && b[j] != '\'' && b[j] != '\n' && j < i+12 {
					j++
				}
				if j < n && b[j] == '\'' {
					blank(i, j+1)
					i = j + 1
					continue
				}
			}
			i++
			continue
		}
		// cadenas
		if strings.IndexByte(c.quotes, ch) >= 0 || strings.IndexByte(c.multi, ch) >= 0 {
			multi := strings.IndexByte(c.multi, ch) >= 0 || (c.dqMulti && ch == '"')
			j := i + 1
			for j < n {
				if b[j] == '\\' && j+1 < n {
					j += 2
					continue
				}
				if b[j] == ch {
					j++
					break
				}
				if b[j] == '\n' && !multi {
					break
				}
				j++
			}
			blank(i, j)
			i = j
			continue
		}
		i++
	}
	return string(out)
}

func isWordByte(c byte) bool {
	return c == '_' || c == '$' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

// Familias de enmascarado.
var (
	maskC      = maskCfg{line: []string{"//"}, block: [][2]string{{"/*", "*/"}}, quotes: `"'`}
	maskJS     = maskCfg{line: []string{"//"}, block: [][2]string{{"/*", "*/"}}, quotes: `"'`, multi: "`"}
	maskJava   = maskCfg{line: []string{"//"}, block: [][2]string{{"/*", "*/"}}, quotes: `"'`, triple: true}
	maskCSharp = maskCfg{line: []string{"//"}, block: [][2]string{{"/*", "*/"}}, quotes: `"'`, triple: true, verbatim: true}
	maskKotlin = maskCfg{line: []string{"//"}, block: [][2]string{{"/*", "*/"}}, nest: true, quotes: `"'`, triple: true}
	maskSwift  = maskCfg{line: []string{"//"}, block: [][2]string{{"/*", "*/"}}, nest: true, quotes: `"'`, triple: true}
	maskRust   = maskCfg{line: []string{"//"}, block: [][2]string{{"/*", "*/"}}, nest: true, quotes: `"`, dqMulti: true, rust: true}
	maskPHP    = maskCfg{line: []string{"//", "#"}, block: [][2]string{{"/*", "*/"}}, quotes: `"'`}
	maskPython = maskCfg{line: []string{"#"}, quotes: `"'`, triple: true}
	maskRuby   = maskCfg{line: []string{"#"}, quotes: `"'`}
	maskShell  = maskCfg{line: []string{"#"}, quotes: `"'`, hashWord: true}
)
