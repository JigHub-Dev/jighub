package debilitadas

import (
	"regexp"
	"slices"
	"strings"
)

// Ruby: los ejemplos de RSpec (y minitest/spec) y las pruebas test_* y «test "…"» de minitest. Los bloques cierran con
// «end» o «}», así que aquí se limpia de nuevo: heredocs, %w[…] y cadenas de varias líneas pueden traer un «end».

var (
	rbRuta = regexp.MustCompile(`(_spec|_test)\.rb$|(^|/)(test|spec)/.*\.rb$`)
	// «?» y «!» van con la palabra: «end?» no cierra nada.
	rbPieza    = regexp.MustCompile(`[A-Za-z_]\w*[?!]?|[{}()\[\];\n]`)
	rbSinFin   = regexp.MustCompile(`^def\s+[\w.]+[?!]?(?:\([^\n]*\))?[ \t]+=[ \t]`)
	rbClase    = regexp.MustCompile(`^(?:class|module)[ \t]+([A-Z][\w:]*)`)
	rbDef      = regexp.MustCompile(`^def[ \t]+(?:self\.)?(\w+[?!]?)`)
	rbModif    = regexp.MustCompile(`\b(?:if|unless|while|until|rescue)\b`)
	rbVuelve   = regexp.MustCompile(`^\s*return(?:[ \t]+nil)?[ \t]*(?:;|\n|$)`)
	rbHeredoc  = regexp.MustCompile("^<<(?:[-~][\"'`]?([A-Za-z_]\\w*)|[\"'`]?([A-Z_]\\w*))[\"'`]?")
	rbPorCien  = regexp.MustCompile(`^%([qQwWiIrsx]?)([\[({<|])`)
	rbEtiqueta = regexp.MustCompile(`,\s*:(skip|pending|focus)\b|[,(]\s*(skip|pending|focus):\s*(?:true\b|["'])`)
	rbOtroArg  = regexp.MustCompile(`^\s*,\s*["']`)
	rbConstant = regexp.MustCompile(`^:?[\w:]+[?!]?`)
)

func init() {
	registrar(&lenguaje{
		nombre: "ruby",
		es:     rbRuta.MatchString,
		sintaxis: sintaxis{linea: []string{"#"}, bloque: [][2]string{{"=begin\n", "=end"}},
			cadenas: []string{`"`, `'`}, regex: true},
		leer: leerRuby,
		// En Ruby una ayuda se llama sin paréntesis, al empezar la línea.
		llamada: regexp.MustCompile(`(?m)^[ \t]*([a-z_]\w*)[?!]?`),
		comprueba: regexp.MustCompile(`\b(?:expect|is_expected|are_expected|should|should_not|should_receive|should_not_receive|flunk|assert|refute)\b` +
			`|\b(?:assert|refute|expect)_\w+|\.(?:must|wont)_\w+`),
		bucle: regexp.MustCompile(`\.(?:each\w*|times|map|all\?)|\bfor\b`),
	})
}

// Lo que se puede llamar al empezar una sentencia: grupos y ejemplos.
const (
	rbGrupo = iota + 1
	rbEjemplo
)

var rbDSL = map[string]int{
	"describe": rbGrupo, "context": rbGrupo, "feature": rbGrupo, "example_group": rbGrupo, "shared_examples": rbGrupo,
	"shared_examples_for": rbGrupo, "shared_context": rbGrupo, "fdescribe": rbGrupo, "fcontext": rbGrupo,
	"ffeature": rbGrupo, "xdescribe": rbGrupo, "xcontext": rbGrupo, "xfeature": rbGrupo,
	"it": rbEjemplo, "specify": rbEjemplo, "example": rbEjemplo, "scenario": rbEjemplo, "its": rbEjemplo,
	"fit": rbEjemplo, "fspecify": rbEjemplo, "fexample": rbEjemplo, "fscenario": rbEjemplo, "focus": rbEjemplo,
	"xit": rbEjemplo, "xspecify": rbEjemplo, "xexample": rbEjemplo, "xscenario": rbEjemplo,
	"skip": rbEjemplo, "pending": rbEjemplo, "test": rbEjemplo,
}

// rbAbierto es algo sin cerrar: un paréntesis o un bloque.
type rbAbierto struct {
	clase                     string // "{", "(", "[", "do", "def", "if"…
	nombre                    string // de la clase o el grupo
	prueba                    *bloque
	grupo                     bool
	saltada, sola             bool
	rescata, vuelve           bool
	ayuda                     string // nombre del def que no es prueba
	desde, linea, delimitador int    // delimitador: posición de «do» o «{»
}

// rbLlamada es un grupo o un ejemplo que aún no abrió su bloque.
type rbLlamada struct {
	palabra          string
	pos, args, nivel int
}

func leerRuby(core fuente) (out lectura) {
	f := fuente{ruta: core.ruta, orig: core.orig, limpio: rbLimpia(core.orig)}
	l := f.limpio
	var pila []*rbAbierto
	var llamada *rbLlamada
	lineaIni, lazo := 0, false

	dentroDePrueba := func() (int, *rbAbierto) {
		for i, a := range slices.Backward(pila) {
			if a.prueba != nil || a.ayuda != "" {
				return i, a
			}
		}
		return -1, nil
	}
	hayGrupo := func() bool { return slices.ContainsFunc(pila, func(a *rbAbierto) bool { return a.grupo }) }
	hayClase := func() bool { return slices.ContainsFunc(pila, func(a *rbAbierto) bool { return a.clase == "class" }) }
	// nueva prepara una prueba con lo que le pasan sus grupos.
	nueva := func(nombre string, pos int) *bloque {
		b := &bloque{linea: lineaDe(l, pos)}
		var ruta []string
		for _, a := range pila {
			if a.nombre != "" {
				ruta = append(ruta, a.nombre)
			}
			b.saltada, b.sola = b.saltada || a.saltada, b.sola || a.sola
		}
		sep := " "
		if hayClase() {
			sep = "."
		}
		b.nombre = strings.Join(append(ruta, nombre), sep)
		return b
	}
	// resuelve dice qué es una llamada; con bloque devuelve lo que se apila, y sin él solo vale un ejemplo pendiente.
	resuelve := func(c *rbLlamada, hasta int, conBloque bool) *rbAbierto {
		_, en := dentroDePrueba()
		if en != nil {
			return nil
		}
		tipo := rbDSL[c.palabra]
		valido := hayGrupo()
		if c.palabra == "test" {
			valido = hayClase()
		}
		if tipo == rbEjemplo && !valido {
			return nil
		}
		args := l[c.args:hasta]
		desc, despues := "", c.args
		for despues < hasta && strings.IndexByte(" \t\n(", l[despues]) >= 0 {
			despues++
		}
		if s, ok := cadenaEn(f, despues); ok {
			desc = s
		} else if m := rbConstant.FindString(l[despues:hasta]); m != "" && m != "do" {
			desc = strings.TrimPrefix(m, ":")
			if resto := l[despues+len(m) : hasta]; rbOtroArg.MatchString(resto) {
				s, _ := cadenaEn(f, despues+len(m)+strings.IndexAny(resto, `"'`))
				desc += " " + s
			}
		}
		saltada := c.palabra[0] == 'x' || c.palabra == "skip" || c.palabra == "pending"
		sola := c.palabra == "focus" || c.palabra[0] == 'f' && c.palabra != "feature"
		for _, m := range rbEtiqueta.FindAllStringSubmatch(args, -1) {
			if m[1]+m[2] == "focus" {
				sola = true
			} else {
				saltada = true
			}
		}
		if tipo == rbGrupo {
			if !conBloque {
				return nil
			}
			return &rbAbierto{grupo: true, nombre: desc, saltada: saltada, sola: sola}
		}
		if !conBloque {
			// Un ejemplo con descripción y sin bloque queda pendiente: no corre.
			if _, ok := cadenaEn(f, despues); ok && c.palabra != "skip" && c.palabra != "pending" {
				b := nueva(desc, c.pos)
				b.saltada, b.desde, b.hasta = true, hasta, hasta
				out.pruebas = append(out.pruebas, *b)
			}
			return nil
		}
		nombre := desc
		if desc == "" {
			nombre = "it" // los de una línea comparten nombre y se emparejan por lo que hacen
		} else if c.palabra == "its" {
			nombre = "its " + desc
		}
		b := nueva(nombre, c.pos)
		b.saltada, b.sola = b.saltada || saltada, b.sola || sola
		return &rbAbierto{prueba: b}
	}
	abre := func(a *rbAbierto, clase string, pos, fin int) {
		a.clase, a.delimitador, a.desde = clase, pos, fin
		// Los parámetros del bloque no son parte del cuerpo.
		if clase == "do" || clase == "{" {
			if resto := strings.TrimLeft(l[fin:], " \t"); strings.HasPrefix(resto, "|") {
				if n := strings.IndexByte(resto[1:], '|'); n >= 0 {
					a.desde = len(l) - len(resto) + n + 2
				}
			}
		}
		pila = append(pila, a)
	}
	cierra := func(pos int) {
		a := pila[len(pila)-1]
		pila = pila[:len(pila)-1]
		desde := min(a.desde, pos)
		switch {
		case a.prueba != nil:
			b := *a.prueba
			b.desde, b.hasta = desde, pos
			b.saltada = b.saltada || rbVuelve.MatchString(l[desde:pos])
			out.pruebas = append(out.pruebas, b)
		case a.ayuda != "":
			out.ayudas = append(out.ayudas, bloque{nombre: a.ayuda, desde: desde, hasta: pos, linea: a.linea})
		}
	}

	for _, m := range rbPieza.FindAllStringIndex(l, -1) {
		pos, fin := m[0], m[1]
		w := l[pos:fin]
		antes := strings.TrimSpace(l[lineaIni:pos])
		switch w {
		case "\n", ";":
			if llamada != nil && len(pila) <= llamada.nivel && (w == ";" || !rbSigue(antes)) {
				resuelve(llamada, pos, false)
				llamada = nil
			}
			lazo = false
			if w == "\n" {
				lineaIni = fin
			}
			continue
		case "(", "[":
			pila = append(pila, &rbAbierto{clase: w})
			continue
		case "{":
			a := &rbAbierto{}
			if llamada != nil {
				// Solo «it {» e «it(…) {» abren el bloque del ejemplo; otra llave es un dato.
				previo := strings.TrimRight(l[llamada.args:pos], " \t")
				if previo == "" || strings.HasPrefix(previo, "(") && cierre(l, llamada.args) == llamada.args+len(previo) {
					if d := resuelve(llamada, pos, true); d != nil {
						a = d
					}
					llamada = nil
				}
			}
			abre(a, "{", pos, fin)
			continue
		case ")", "]", "}":
			par := map[string]string{")": "(", "]": "[", "}": "{"}[w]
			if i := rbUltimo(pila, par); i >= 0 {
				pila = pila[:i+1]
				cierra(pos)
			}
			continue
		}
		var previo, sig byte
		if pos > 0 {
			previo = l[pos-1]
		}
		if fin < len(l) {
			sig = l[fin]
		}
		rspec := previo == '.' && antes == "RSpec."
		if previo == '.' && !rspec || previo == ':' || previo == '@' || previo == '$' ||
			sig == ':' && !strings.HasPrefix(l[fin:], "::") {
			continue
		}
		switch w {
		case "end":
			for len(pila) > 0 && strings.Contains("([{", pila[len(pila)-1].clase) {
				pila = pila[:len(pila)-1]
			}
			if len(pila) > 0 {
				cierra(pos)
			}
			continue
		case "do":
			if lazo {
				lazo = false
				continue
			}
			a := &rbAbierto{}
			if llamada != nil && len(pila) <= llamada.nivel {
				if d := resuelve(llamada, pos, true); d != nil {
					a = d
				}
				llamada = nil
			}
			abre(a, "do", pos, fin)
			continue
		case "if", "unless", "while", "until", "for":
			if rbAbreSentencia(l, lineaIni, antes) {
				abre(&rbAbierto{}, w, pos, fin)
				lazo = w == "while" || w == "until" || w == "for"
			}
			continue
		case "case", "begin":
			abre(&rbAbierto{}, w, pos, fin)
			continue
		case "class", "module":
			a := &rbAbierto{}
			if m := rbClase.FindStringSubmatch(l[pos:]); m != nil {
				a.nombre = m[1]
			}
			abre(a, w, pos, fin)
			continue
		case "def":
			m := rbDef.FindStringSubmatch(l[pos:])
			hasta := pos + strings.IndexByte(l[pos:]+"\n", '\n')
			if rbSinFin.MatchString(l[pos:hasta]) {
				continue
			}
			a := &rbAbierto{linea: lineaDe(l, pos)}
			// El cuerpo empieza tras el nombre y sus parámetros.
			desde := hasta
			if m != nil {
				desde = pos + len(m[0])
				if desde < len(l) && l[desde] == '(' {
					desde = cierre(l, desde)
				}
				if _, en := dentroDePrueba(); en == nil {
					if strings.HasPrefix(m[1], "test_") {
						a.prueba = nueva(m[1], pos)
					} else {
						a.ayuda = strings.TrimRight(m[1], "?!") // quien la llama se busca sin ellos
					}
				}
			}
			abre(a, "def", pos, desde)
			continue
		case "rescue":
			if len(pila) > 0 {
				pila[len(pila)-1].rescata = true
			}
			continue
		case "return", "next":
			if _, en := dentroDePrueba(); en != nil {
				en.vuelve = true
			}
			continue
		}
		enSentencia := antes == "" || rspec || rbEmpieza(antes)
		if !enSentencia || sig == '.' || sig == '[' || strings.HasPrefix(strings.TrimLeft(l[fin:], " \t"), "=") {
			continue
		}
		i, en := dentroDePrueba()
		if en != nil {
			if (w == "skip" || w == "pending") && en.prueba != nil && !en.vuelve && !rbModif.MatchString(rbResto(l, pos)) &&
				!slices.ContainsFunc(pila[i+1:], func(a *rbAbierto) bool { return a.clase != "(" && (a.clase != "begin" || a.rescata) }) {
				en.prueba.saltada = true
			}
			continue
		}
		if rbDSL[w] != 0 && (sig == 0 || strings.IndexByte(" \t\n({;", sig) >= 0) {
			llamada = &rbLlamada{palabra: w, pos: pos, args: fin, nivel: len(pila)}
			// «it {» no deja nada entre la palabra y la llave.
			for llamada.args < len(l) && (l[llamada.args] == ' ' || l[llamada.args] == '\t') {
				llamada.args++
			}
		}
	}
	if llamada != nil {
		resuelve(llamada, len(l), false)
	}
	return out
}

func rbUltimo(pila []*rbAbierto, clase string) int {
	for i, a := range slices.Backward(pila) {
		if a.clase == clase {
			return i
		}
		if !strings.Contains("([{", a.clase) {
			break
		}
	}
	return -1
}

// rbSigue dice si la sentencia continúa en la línea siguiente.
func rbSigue(linea string) bool {
	return linea != "" && strings.IndexByte(`,\+&|(.`, linea[len(linea)-1]) >= 0
}

// rbEmpieza dice si tras antes, en la misma línea, empieza una sentencia.
func rbEmpieza(antes string) bool {
	if strings.IndexByte(";{|", antes[len(antes)-1]) >= 0 {
		return true
	}
	campos := strings.Fields(antes)
	return slices.Contains([]string{"do", "then", "else", "begin"}, campos[len(campos)-1])
}

// rbAbreSentencia distingue «if x … end» de «algo if x».
func rbAbreSentencia(l string, lineaIni int, antes string) bool {
	if antes == "" {
		return !strings.HasSuffix(strings.TrimRight(l[:lineaIni], " \t\r\n"), `\`)
	}
	if strings.IndexByte("=([{,;|&+-*/<>", antes[len(antes)-1]) >= 0 {
		return true
	}
	campos := strings.Fields(antes)
	return slices.Contains([]string{"do", "then", "else", "begin", "and", "or", "not"}, campos[len(campos)-1])
}

// rbResto es lo que queda de la sentencia que empieza en pos.
func rbResto(l string, pos int) string {
	for i := pos; i < len(l); i++ {
		if l[i] == ';' || l[i] == '\n' && !rbSigue(strings.TrimSpace(l[pos:i])) {
			return l[pos:i]
		}
	}
	return l[pos:]
}

// rbLimpia deja en blanco comentarios, cadenas, heredocs, %w[…] y expresiones regulares, sin mover ninguna posición.
func rbLimpia(src string) string {
	out := []byte(src)
	blanco := func(a, b int) {
		for i := a; i < min(b, len(out)); i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	finLinea := func(i int) int {
		if n := strings.IndexByte(src[i:], '\n'); n >= 0 {
			return i + n
		}
		return len(src)
	}
	var heredocs []string
	for i := 0; i < len(src); {
		c, inicio := src[i], i == 0 || src[i-1] == '\n'
		switch {
		case c == '\n' && len(heredocs) > 0:
			i++
			for _, id := range heredocs {
				for i < len(src) {
					fin := finLinea(i)
					ultima := strings.TrimSpace(src[i:fin]) == id
					blanco(i, fin)
					i = fin + 1
					if ultima {
						break
					}
				}
			}
			heredocs = nil
			// El salto anterior a la línea siguiente sigue en su sitio.
		case c == '#':
			fin := finLinea(i)
			blanco(i, fin)
			i = fin
		case inicio && strings.HasPrefix(src[i:], "=begin"):
			fin := len(src)
			if n := strings.Index(src[i:], "\n=end"); n >= 0 {
				fin = finLinea(i + n + 1)
			}
			blanco(i, fin)
			i = fin
		case inicio && strings.HasPrefix(src[i:], "__END__"):
			blanco(i, len(src))
			i = len(src)
		case c == '"' || c == '\'' || c == '`':
			j := rbCierra(src, i+1, 0, c, c != '\'')
			blanco(i+1, j-1)
			i = j
		case c == '%':
			m := rbPorCien.FindStringSubmatch(src[i:min(len(src), i+3)])
			if m == nil || m[1] == "" && !puedeRegex(out[:i]) {
				i++
				continue
			}
			abre, fin := m[2][0], m[2][0]
			switch abre {
			case '[':
				fin = ']'
			case '(':
				fin = ')'
			case '{':
				fin = '}'
			case '<':
				fin = '>'
			}
			desde := i + len(m[0])
			j := rbCierra(src, desde, abre, fin, false)
			blanco(desde, j-1)
			i = j
		case c == '/' && (puedeRegex(out[:i]) || i > 1 && src[i-1] == ' ' && i+1 < len(src) && src[i+1] != ' ' && src[i+1] != '='):
			if j := finRegex(src, i+1); j > 0 {
				blanco(i+1, j-1)
				i = j
			} else {
				i++
			}
		case c == '<' && strings.HasPrefix(src[i:], "<<"):
			m := rbHeredoc.FindStringSubmatch(src[i:finLinea(i)])
			if m == nil {
				i += 2
				continue
			}
			heredocs = append(heredocs, m[1]+m[2])
			blanco(i+2, i+len(m[0]))
			i += len(m[0])
		case (c == '?' || c == '$') && i+1 < len(src) && strings.IndexByte(`"'#{}`, src[i+1]) >= 0 &&
			(c == '$' || i > 0 && strings.IndexByte(" (,[=", src[i-1]) >= 0):
			blanco(i+1, i+2) // un carácter suelto, como ?" o $'
			i += 2
		default:
			i++
		}
	}
	return string(out)
}

// rbCierra devuelve la posición siguiente a fin, contando los abre anidados y lo que va en «#{…}».
func rbCierra(src string, i int, abre, fin byte, interpola bool) int {
	depth := 0
	for i < len(src) {
		switch {
		case src[i] == '\\':
			i++
		case src[i] == fin:
			if depth == 0 {
				return i + 1
			}
			depth--
		case abre != 0 && src[i] == abre:
			depth++
		case interpola && strings.HasPrefix(src[i:], "#{"):
			llaves := 0
			for i++; i < len(src); i++ {
				if c := src[i]; c == '{' {
					llaves++
				} else if c == '}' {
					if llaves--; llaves == 0 {
						break
					}
				} else if c == '"' || c == '\'' {
					i = rbCierra(src, i+1, 0, c, c == '"') - 1
				}
			}
		}
		i++
	}
	return len(src)
}
