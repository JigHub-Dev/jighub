package debilitadas

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Java y Kotlin: los métodos con @Test y sus variantes (JUnit, TestNG, kotlin.test) de los archivos de pruebas. Van como
// un solo lenguaje para que pasar una prueba de Java a Kotlin no la dé por borrada.
//
// Aquí están también las piezas comunes de la familia C (prefijo fam), que usan C#, Rust y Swift.

var (
	jvmRuta  = regexp.MustCompile(`(^|/)src/(test|androidTest|\w+Test)/.*\.(java|kt)$|(Test|Tests|IT)\.(java|kt)$`)
	jvmAnot  = regexp.MustCompile(`@(?:[a-z]+:)?([\w.]+)`)
	jvmEntre = regexp.MustCompile(`^(?:\s|\b(?:public|private|protected|internal|open|final|abstract|static|sealed|data|inner|suspend|override|synchronized|inline|strictfp)\b)*$`)
	jvmTipo  = regexp.MustCompile(`\b(enum\s+class|class|interface|enum|record|object)\s+(\w+)`)
	jvmFun   = regexp.MustCompile("\\bfun\\s+(?:<[^>\n]*>\\s*)?(?:[\\w<>?]+\\.)?(`[^`\n]*`|\\w+)\\s*(\\()")
	jvmMet   = regexp.MustCompile(`([\w>\]]+)\s+(\w+)\s*(\()`)
	jvmSalto = regexp.MustCompile(`\bassume(?:True\s*\(\s*(?:"\s*"\s*,\s*)?false|False\s*\(\s*(?:"\s*"\s*,\s*)?true)\b|\bthrow\s+(?:new\s+)?SkipException\s*\(`)
	jvmNunca = regexp.MustCompile(`\benabled\s*=\s*false\b`)
	jvmDatos = regexp.MustCompile(`\bdataProvider\s*=`)
	// La anotación de una clase no hace una prueba de su constructor.
	jvmDeTipo = regexp.MustCompile(`\b(?:class|interface|object|record|enum)\s`)
)

func init() {
	comprueba := regexp.MustCompile(`\b\w*(?:assert|Assert)\w*\s*(?:<[^()\n]*>)?\s*[({]` +
		`|(?:^\s*|[;{]\s*)assert\s+[^\s=;.(]` +
		`|\b(?:verify|coVerify|expect)(?:[A-Z]\w*)?\s*(?:<[^()\n]*>)?\s*[({]` +
		`|\bfail\s*(?:<[^()\n]*>)?\s*\(|\.andExpect\w*\s*[({]|\.should\s*\(` +
		`|\bshould(?:Not)?(?:Be|Contain|Throw|Have|Match|Start|End|Equal)\w*\b`)
	// La línea que solo abre un grupo de comprobaciones no es una más: quitar el grupo no quita nada.
	fontaneria := regexp.MustCompile(`\bassert(?:All|Softly)\s*(?:\(\s*(?:"\s*"\s*,)?)?\s*\{?\s*$`)
	for _, v := range []struct {
		ext    string
		lengua famLengua
	}{{".java", famJava}, {".kt", famKotlin}} {
		registrar(&lenguaje{
			nombre:     "jvm",
			es:         func(p string) bool { return strings.HasSuffix(p, v.ext) && jvmRuta.MatchString(p) },
			limpia:     func(src string) string { return famLimpiar(src, v.lengua) },
			leer:       leerJVM,
			comprueba:  comprueba,
			fontaneria: fontaneria,
			bucle:      famBucle,
		})
	}
}

func leerJVM(f fuente) (out lectura) {
	kotlin := strings.HasSuffix(f.ruta, ".kt")
	grupos := famAnotaciones(f.limpio, jvmAnot, jvmEntre)
	tipos := famTipos(f.limpio, jvmTipo, grupos, jvmEntre)
	for i := range tipos {
		for _, a := range tipos[i].anots {
			switch famBase(a.nombre) {
			case "Disabled", "Ignore":
				tipos[i].saltada = true
			case "Test": // TestNG: toda la clase
				tipos[i].prueba = true
				tipos[i].saltada = tipos[i].saltada || jvmNunca.MatchString(a.texto(f.limpio))
			}
		}
	}
	hechas := map[int]bool{} // paréntesis de las declaraciones que ya son pruebas
	flecha := ""
	if kotlin {
		flecha = "="
	}
	add := func(nombre string, paren int, anots []famAnot) {
		desde, hasta, ok := famBloque(f.limpio, paren, flecha)
		if !ok || hechas[paren] {
			return
		}
		hechas[paren] = true
		b := bloque{nombre: famNombre(tipos, paren, nombre), desde: desde, hasta: hasta, linea: lineaDe(f.limpio, paren)}
		b.saltada = famEnSaltada(tipos, paren) || famSalta(f.limpio, desde, hasta, jvmSalto)
		for _, a := range anots {
			switch famBase(a.nombre) {
			case "Disabled", "Ignore":
				b.saltada = true
			case "Test":
				b.saltada = b.saltada || jvmNunca.MatchString(a.texto(f.limpio))
			}
		}
		b.casos = jvmCasos(f, anots)
		out.pruebas = append(out.pruebas, b)
	}
	for _, g := range grupos {
		if !slices.ContainsFunc(g.anots, func(a famAnot) bool {
			switch famBase(a.nombre) {
			case "Test", "ParameterizedTest", "RepeatedTest", "TestFactory", "TestTemplate":
				return true
			}
			return false
		}) {
			continue
		}
		if nombre, paren, ok := famFirma(f, g.fin); ok && !jvmDeTipo.MatchString(f.limpio[g.fin:paren]) {
			add(nombre, paren, g.anots)
		}
	}
	re := jvmMet
	if kotlin {
		re = jvmFun
	}
	for _, m := range re.FindAllStringSubmatchIndex(f.limpio, -1) {
		g := 1
		if !kotlin {
			g = 2
			switch f.limpio[m[2]:m[3]] {
			case "new", "return", "else", "throw", "case":
				continue
			}
		}
		nombre, paren := f.orig[m[2*g]:m[2*g+1]], m[2*g+2]
		if famControl[nombre] || hechas[paren] {
			continue
		}
		if t := famTipoDe(tipos, paren); t != nil && t.prueba {
			linea := f.limpio[strings.LastIndexAny(f.limpio[:m[0]], "\n{};")+1 : m[2*g]]
			// Un constructor no es una prueba.
			if kotlin && !strings.Contains(linea, "private") || !kotlin && strings.Contains(linea, "public") && !famModificador[f.limpio[m[2]:m[3]]] {
				add(nombre, paren, nil)
				continue
			}
		}
		if desde, hasta, ok := famBloque(f.limpio, paren, flecha); ok {
			out.ayudas = append(out.ayudas, bloque{nombre: nombre, desde: desde, hasta: hasta, linea: lineaDe(f.limpio, paren)})
		}
	}
	out.ayudas = famFuera(out.ayudas, out.pruebas)
	return out
}

// jvmCasos cuenta las filas que las anotaciones dan a una prueba con parámetros.
func jvmCasos(f fuente, anots []famAnot) (n int) {
	for _, a := range anots {
		switch famBase(a.nombre) {
		case "Test":
			if jvmDatos.MatchString(a.texto(f.limpio)) {
				return casosSinCuenta
			}
		case "NullSource", "EmptySource":
			n++
		case "NullAndEmptySource":
			n += 2
		case "MethodSource", "FieldSource", "CsvFileSource", "ArgumentsSource", "EnumSource":
			return casosSinCuenta
		case "ValueSource", "CsvSource":
			n += jvmFilas(f, a)
		}
	}
	return n
}

func jvmFilas(f fuente, a famAnot) (n int) {
	if a.args < 0 {
		return 0
	}
	for _, r := range famArgs(f.limpio, a.args) {
		nombre, pos := famNombrado(f.limpio, r)
		if nombre == "textBlock" {
			// Cada línea del bloque es una fila, salvo las vacías y los comentarios.
			texto := strings.Trim(strings.TrimSpace(f.orig[pos:r[1]]), `"`)
			for line := range strings.SplitSeq(texto, "\n") {
				if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
					n++
				}
			}
			continue
		}
		if nombre != "" && nombre != "value" && famBase(a.nombre) == "CsvSource" {
			continue
		}
		switch valor := f.limpio[pos:r[1]]; {
		case valor[0] == '{' || valor[0] == '[':
			n += elementos(f.limpio, pos)
		case strings.Contains(valor, "rrayOf("):
			n += elementos(f.limpio, pos+strings.IndexByte(valor, '('))
		default:
			n++
		}
	}
	return n
}

// Lo común de la familia C.

type famLengua int

const (
	famJava famLengua = iota
	famKotlin
	famCSharp
	famRust
	famSwift
)

var (
	famBucle   = regexp.MustCompile(`\b(?:for|foreach|while)\b|\.(?:forEach|for_each|ForEach)\b`)
	famVuelve  = regexp.MustCompile(`^\s*return(?:\s+Ok\s*\(\s*\(\s*\)\s*\))?\s*(?:;|\n|$)`)
	famReturn  = regexp.MustCompile(`\breturn\b`)
	famSinLlav = regexp.MustCompile(`^\s*(?:(?:\}\s*)?else|(?:(?:\}\s*)?else\s+)?if\s*\(.*\))\s*$`)
	famPrevio  = regexp.MustCompile("(`[^`\n]*`|\\w+)\\s*(?:<[^<>()\n]*(?:<[^<>()\n]*>[^<>()\n]*)*>)?\\s*(\\()")
	famIgual   = regexp.MustCompile(`^\s*(\w+)\s*=[^=>]`)
)

// famControl son las palabras que van antes de un paréntesis sin ser el nombre de una función.
var famControl = map[string]bool{"if": true, "for": true, "foreach": true, "while": true, "switch": true, "catch": true,
	"synchronized": true, "lock": true, "using": true, "fixed": true, "return": true, "new": true, "await": true, "when": true}

var famModificador = map[string]bool{"public": true, "private": true, "protected": true, "internal": true, "static": true,
	"async": true, "virtual": true, "override": true, "sealed": true, "unsafe": true, "new": true, "extern": true}

// famLimpiar es como limpiar, pero sabe de comentarios anidados, cadenas crudas, interpolaciones y el ' de Rust.
func famLimpiar(src string, l famLengua) string {
	out := []byte(src)
	blanco := func(a, b int) {
		for i := a; i < min(b, len(out)); i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	for i := 0; i < len(src); {
		if n := famComentario(src, i, l); n > 0 {
			blanco(i, i+n)
			i += n
			continue
		}
		if l == famCSharp && src[i] == '#' && strings.TrimSpace(src[strings.LastIndexByte(src[:i], '\n')+1:i]) == "" {
			n := famDirectiva(src[i:])
			blanco(i, i+n)
			i += n
			continue
		}
		if ini, fin, sigue, ok := famLiteral(src, i, l); ok {
			blanco(ini, fin)
			i = max(sigue, i+1)
			continue
		}
		i++
	}
	return string(out)
}

// famComentario es el largo del comentario que empieza en i, o 0.
func famComentario(src string, i int, l famLengua) int {
	rest := src[i:]
	if strings.HasPrefix(rest, "//") {
		if n := strings.IndexByte(rest, '\n'); n >= 0 {
			return n
		}
		return len(rest)
	}
	if !strings.HasPrefix(rest, "/*") {
		return 0
	}
	anida := l == famKotlin || l == famRust || l == famSwift
	depth := 0
	for j := 0; j+1 < len(rest); j++ {
		switch {
		case anida && rest[j] == '/' && rest[j+1] == '*':
			depth++
			j++
		case rest[j] == '*' && rest[j+1] == '/' && j > 1:
			if depth--; depth <= 0 {
				return j + 2
			}
			j++
		}
	}
	return len(rest)
}

var famNuncaSi = regexp.MustCompile(`^#\s*if\s+false\b`)

// famDirectiva es el largo de una línea de preprocesador de C#; la de «#if false», con todo lo que apaga.
func famDirectiva(rest string) int {
	n := strings.IndexByte(rest, '\n')
	if n < 0 {
		return len(rest)
	}
	if !famNuncaSi.MatchString(rest) {
		return n
	}
	depth := 1
	for n < len(rest) {
		fin := strings.IndexByte(rest[n+1:], '\n')
		if fin < 0 {
			return len(rest)
		}
		line := strings.TrimSpace(rest[n+1 : n+1+fin])
		switch {
		case strings.HasPrefix(line, "#if"):
			depth++
		case strings.HasPrefix(line, "#endif"):
			depth--
		}
		if depth == 0 || depth == 1 && strings.HasPrefix(line, "#el") {
			return n + 1
		}
		n += 1 + fin
	}
	return n
}

type famCadena struct {
	escape string // comienzo de un escape; vacío en las crudas
	interp string // comienzo de una interpolación
	doble  bool   // "" es una comilla (C# @"…")
	varias bool   // sigue en otras líneas
}

// famLiteral lee la cadena o el carácter que empieza en i: ini y fin rodean su contenido y sigue va tras el cierre.
func famLiteral(src string, i int, l famLengua) (ini, fin, sigue int, ok bool) {
	c := src[i]
	lee := func(desde int, cierra string, k famCadena) (int, int, int, bool) {
		a, b := famHasta(src, desde, cierra, k, l)
		return desde, a, b, true
	}
	switch l {
	case famJava, famKotlin:
		interp := ""
		if l == famKotlin {
			interp = "${"
		}
		switch {
		case strings.HasPrefix(src[i:], `"""`) && l == famKotlin:
			return lee(i+3, `"""`, famCadena{interp: interp, varias: true})
		case strings.HasPrefix(src[i:], `"""`):
			return lee(i+3, `"""`, famCadena{escape: `\`, varias: true})
		case c == '"':
			return lee(i+1, `"`, famCadena{escape: `\`, interp: interp})
		case c == '\'':
			return lee(i+1, `'`, famCadena{escape: `\`})
		case c == '`' && l == famKotlin:
			return lee(i+1, "`", famCadena{})
		}
	case famCSharp:
		if c == '\'' {
			return lee(i+1, `'`, famCadena{escape: `\`})
		}
		j := i
		for j < len(src) && (src[j] == '$' || src[j] == '@') {
			j++
		}
		if j >= len(src) || src[j] != '"' {
			return 0, 0, 0, false
		}
		k := famCadena{escape: `\`}
		if strings.Contains(src[i:j], "$") {
			k.interp = "{"
		}
		if strings.Contains(src[i:j], "@") {
			k.escape, k.doble, k.varias = "", true, true
			return lee(j+1, `"`, k)
		}
		n := len(src[j:]) - len(strings.TrimLeft(src[j:], `"`))
		if n >= 3 {
			return lee(j+n, src[j:j+n], famCadena{varias: true})
		}
		return lee(j+1, `"`, k)
	case famRust:
		switch c {
		case '"':
			return lee(i+1, `"`, famCadena{escape: `\`, varias: true})
		case '\'':
			if i+1 < len(src) && src[i+1] == '\\' {
				return lee(i+1, `'`, famCadena{escape: `\`})
			}
			_, n := utf8.DecodeRuneInString(src[i+1:])
			if i+1+n < len(src) && src[i+1+n] == '\'' {
				return i + 1, i + 1 + n, i + 2 + n, true
			}
		case 'r':
			p := i // el prefijo puede ser br o cr
			if p > 0 && (src[p-1] == 'b' || src[p-1] == 'c') {
				p--
			}
			if p > 0 && famDeNombre(src[p-1]) {
				break
			}
			j := i + 1
			for j < len(src) && src[j] == '#' {
				j++
			}
			if j < len(src) && src[j] == '"' {
				return lee(j+1, `"`+src[i+1:j], famCadena{varias: true})
			}
		}
	case famSwift:
		if c == '`' {
			return lee(i+1, "`", famCadena{})
		}
		j := i
		for j < len(src) && src[j] == '#' {
			j++
		}
		if j >= len(src) || src[j] != '"' {
			return 0, 0, 0, false
		}
		hash := src[i:j]
		q, varias := `"`, false
		if strings.HasPrefix(src[j:], `"""`) {
			q, varias = `"""`, true
		}
		return lee(j+len(q), q+hash, famCadena{escape: `\` + hash, interp: `\` + hash + `(`, varias: varias})
	}
	return 0, 0, 0, false
}

func famDeNombre(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// famHasta busca el cierre de una cadena: devuelve dónde acaba lo de dentro y dónde sigue el código.
func famHasta(src string, i int, cierra string, k famCadena, l famLengua) (fin, sigue int) {
	for i < len(src) {
		switch {
		case k.interp == "{" && (strings.HasPrefix(src[i:], "{{") || strings.HasPrefix(src[i:], "}}")):
			i += 2
			continue
		case k.interp != "" && strings.HasPrefix(src[i:], k.interp):
			i = famInterpolacion(src, i+len(k.interp), k.interp[len(k.interp)-1], l)
			continue
		case k.escape != "" && strings.HasPrefix(src[i:], k.escape):
			i += len(k.escape) + 1
			continue
		case k.doble && strings.HasPrefix(src[i:], `""`):
			i += 2
			continue
		case strings.HasPrefix(src[i:], cierra):
			// En """a"""" las comillas de más son del texto.
			for len(cierra) >= 3 && cierra[len(cierra)-1] == '"' && i+len(cierra) < len(src) && src[i+len(cierra)] == '"' {
				i++
			}
			return i, i + len(cierra)
		case src[i] == '\n' && !k.varias:
			return i, i
		}
		i++
	}
	return len(src), len(src)
}

// famInterpolacion salta el código de una interpolación, que puede traer otras cadenas.
func famInterpolacion(src string, i int, abre byte, l famLengua) int {
	cierra := byte('}')
	if abre == '(' {
		cierra = ')'
	}
	for depth := 1; i < len(src); {
		if n := famComentario(src, i, l); n > 0 {
			i += n
			continue
		}
		if _, _, sigue, ok := famLiteral(src, i, l); ok {
			i = max(sigue, i+1)
			continue
		}
		switch src[i] {
		case abre:
			depth++
		case cierra:
			if depth--; depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return len(src)
}

// famAnot es una anotación o atributo: args es la posición de su paréntesis, o -1.
type famAnot struct {
	nombre    string
	pos, args int
}

func (a famAnot) texto(limpio string) string {
	if a.args < 0 {
		return ""
	}
	return limpio[a.args:cierre(limpio, a.args)]
}

// famGrupo son las anotaciones seguidas de una misma declaración; fin va tras la última.
type famGrupo struct {
	anots []famAnot
	fin   int
}

func famAnotaciones(limpio string, re, entre *regexp.Regexp) (out []famGrupo) {
	fin := 0
	for _, m := range re.FindAllStringSubmatchIndex(limpio, -1) {
		if m[0] < fin { // dentro de los argumentos de otra
			continue
		}
		a := famAnot{nombre: limpio[m[2]:m[3]], pos: m[0], args: -1}
		fin = m[1]
		if j := m[1] + len(limpio[m[1]:]) - len(strings.TrimLeft(limpio[m[1]:], " \t")); j < len(limpio) && limpio[j] == '(' {
			a.args, fin = j, cierre(limpio, j)
		}
		if n := len(out); n > 0 && entre.MatchString(limpio[out[n-1].fin:a.pos]) {
			out[n-1].anots, out[n-1].fin = append(out[n-1].anots, a), fin
		} else {
			out = append(out, famGrupo{anots: []famAnot{a}, fin: fin})
		}
	}
	return out
}

func famBase(nombre string) string { return nombre[strings.LastIndexByte(nombre, '.')+1:] }

// famAntes son las anotaciones de la declaración que empieza en pos.
func famAntes(limpio string, grupos []famGrupo, entre *regexp.Regexp, pos int) []famAnot {
	i, _ := slices.BinarySearchFunc(grupos, pos+1, func(g famGrupo, p int) int { return g.fin - p })
	if i > 0 && entre.MatchString(limpio[grupos[i-1].fin:pos]) {
		return grupos[i-1].anots
	}
	return nil
}

// famTipo es una clase o algo que envuelve pruebas.
type famTipo struct {
	clase, nombre   string
	desde, hasta    int
	anots           []famAnot
	saltada, prueba bool
}

var famOtraDecl = regexp.MustCompile(`\b(?:fun|val|var|typealias)\b|\b(?:class|interface|object)\s+\w`)

// famTipos halla los tipos con cuerpo; re captura la palabra que los declara y el nombre.
func famTipos(limpio string, re *regexp.Regexp, grupos []famGrupo, entre *regexp.Regexp) (out []famTipo) {
	for _, m := range re.FindAllStringSubmatchIndex(limpio, -1) {
		t := famTipo{clase: limpio[m[2]:m[3]], nombre: limpio[m[4]:m[5]]}
		switch t.nombre {
		case "func", "var", "let", "fun":
			continue
		}
		var fuera strings.Builder // la cabecera sin lo que va entre paréntesis
		i := m[1]
		for i < len(limpio) && limpio[i] != '{' && limpio[i] != ';' && limpio[i] != '}' && limpio[i] != ')' {
			if limpio[i] == '(' || limpio[i] == '[' {
				i = cierre(limpio, i)
				continue
			}
			fuera.WriteByte(limpio[i])
			i++
		}
		if i >= len(limpio) || limpio[i] != '{' || famOtraDecl.MatchString(fuera.String()) {
			continue
		}
		t.desde, t.hasta, t.anots = i, cierre(limpio, i), famAntes(limpio, grupos, entre, m[0])
		out = append(out, t)
	}
	return out
}

// famTipoDe es el tipo más cercano que envuelve pos.
func famTipoDe(tipos []famTipo, pos int) (t *famTipo) {
	for i := range tipos {
		if tipos[i].desde < pos && pos < tipos[i].hasta {
			t = &tipos[i]
		}
	}
	return t
}

func famEnSaltada(tipos []famTipo, pos int) bool {
	return slices.ContainsFunc(tipos, func(t famTipo) bool { return t.saltada && t.desde < pos && pos < t.hasta })
}

// famNombre antepone los tipos que envuelven a pos, menos el de fuera: renombrar la clase no renombra sus pruebas.
func famNombre(tipos []famTipo, pos int, nombre string) string {
	var partes []string
	fuera := true
	for _, t := range tipos {
		if t.desde < pos && pos < t.hasta {
			if !fuera {
				partes = append(partes, t.nombre)
			}
			fuera = false
		}
	}
	return strings.Join(append(partes, nombre), ".")
}

// famFirma halla, desde una posición, el nombre y el paréntesis de parámetros de la declaración que sigue.
func famFirma(f fuente, desde int) (nombre string, paren int, ok bool) {
	for at := desde; at < len(f.limpio); {
		m := famPrevio.FindStringSubmatchIndex(f.limpio[at:])
		if m == nil || strings.ContainsAny(f.limpio[desde:at+m[2]], "{};=") {
			break
		}
		nombre = strings.Trim(f.orig[at+m[2]:at+m[3]], "`")
		if !famModificador[nombre] {
			return nombre, at + m[4], true
		}
		at = cierre(f.limpio, at+m[4]) // una tupla como tipo de vuelta
	}
	return "", 0, false
}

// famBloque da el cuerpo que sigue a los parámetros: entre llaves o, si hay flecha, la expresión que va tras ella.
func famBloque(limpio string, paren int, flecha string) (desde, hasta int, ok bool) {
	for i := cierre(limpio, paren); i < len(limpio); i++ {
		switch limpio[i] {
		case '(', '[':
			i = cierre(limpio, i) - 1
		case '{':
			return i + 1, max(i+1, cierre(limpio, i)-1), true
		case ';', '}', ')', ']':
			return 0, 0, false
		case '=':
			if flecha != "" && strings.HasPrefix(limpio[i:], flecha) {
				i += len(flecha)
				return i, famExpresion(limpio, i), true
			}
		}
	}
	return 0, 0, false
}

// famExpresion es el final de la expresión que empieza en i.
func famExpresion(limpio string, i int) int {
	empezada := false
	for i < len(limpio) {
		switch c := limpio[i]; c {
		case '(', '[', '{':
			i, empezada = cierre(limpio, i), true
			continue
		case ')', ']', '}', ';':
			return i
		case '\n':
			sigue := strings.TrimLeft(limpio[i:], " \t\r\n")
			antes := strings.TrimRight(limpio[:i], " \t\r\n")
			if empezada && !(strings.HasPrefix(sigue, ".") || strings.HasPrefix(sigue, "?") || strings.HasPrefix(sigue, "&&") ||
				strings.HasPrefix(sigue, "||") || strings.HasPrefix(sigue, "+") || antes != "" && strings.ContainsRune(".,+-*/&|=", rune(antes[len(antes)-1]))) {
				return i
			}
		case ' ', '\t', '\r':
		default:
			empezada = true
		}
		i++
	}
	return len(limpio)
}

// famCondicional es como condicional, y además ve el «if» sin llaves de la línea de arriba y la salida temprana.
func famCondicional(limpio string, desde, pos int) bool {
	if condicional(limpio, desde, pos) || famReturn.MatchString(limpio[desde:pos]) {
		return true
	}
	antes := strings.TrimRight(limpio[desde:max(desde, strings.LastIndexByte(limpio[:pos], '\n'))], " \t\r\n")
	return famSinLlav.MatchString(antes[strings.LastIndexByte(antes, '\n')+1:])
}

// famSalta dice si el cuerpo vuelve nada más entrar o se salta sin condición.
func famSalta(limpio string, desde, hasta int, salto *regexp.Regexp) bool {
	cuerpo := limpio[desde:hasta]
	if famVuelve.MatchString(cuerpo) {
		return true
	}
	return slices.ContainsFunc(salto.FindAllStringIndex(cuerpo, -1), func(s []int) bool {
		return !famCondicional(limpio, desde, desde+s[0])
	})
}

// famArgs son los tramos de primer nivel separados por comas dentro del paréntesis o corchete que abre en i.
func famArgs(limpio string, i int) (out [][2]int) {
	end := cierre(limpio, i) - 1
	depth, a := 0, i+1
	add := func(b int) {
		if b > a && strings.TrimSpace(limpio[a:b]) != "" {
			p := a + len(limpio[a:b]) - len(strings.TrimLeft(limpio[a:b], " \t\r\n"))
			out = append(out, [2]int{p, a + len(strings.TrimRight(limpio[a:b], " \t\r\n"))})
		}
	}
	for j := i + 1; j < end; j++ {
		switch limpio[j] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				add(j)
				a = j + 1
			}
		}
	}
	add(end)
	return out
}

// famNombrado separa «nombre = valor»: el nombre, vacío si no lo hay, y dónde empieza el valor.
func famNombrado(limpio string, r [2]int) (string, int) {
	m := famIgual.FindStringSubmatchIndex(limpio[r[0]:r[1]])
	if m == nil {
		return "", r[0]
	}
	p := r[0] + m[3] + strings.IndexByte(limpio[r[0]+m[3]:r[1]], '=') + 1
	return limpio[r[0]+m[2] : r[0]+m[3]], p + len(limpio[p:r[1]]) - len(strings.TrimLeft(limpio[p:r[1]], " \t\r\n"))
}

// famFuera quita las ayudas declaradas dentro de una prueba: lo que comprueban ya está en su cuerpo.
func famFuera(ayudas, pruebas []bloque) []bloque {
	return slices.DeleteFunc(ayudas, func(a bloque) bool {
		return slices.ContainsFunc(pruebas, func(p bloque) bool { return p.desde <= a.desde && a.hasta <= p.hasta })
	})
}
