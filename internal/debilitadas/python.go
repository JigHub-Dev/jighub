package debilitadas

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// Python: las funciones y métodos test* de pytest y unittest. Los bloques van por sangría. pytest no tiene «solo esta».

var (
	pyRuta = regexp.MustCompile(`(^|/)(test_[^/]*|[^/]*_test|tests)\.py$|(^|/)tests/.*\.py$`)
	pyDef  = regexp.MustCompile(`^(?:async\s+)?(def|class)\s+(\w+)`)
	// skipif, skipIf y skipUnless dependen de algo: no casan.
	pyDecoSalta   = regexp.MustCompile(`^@\s*(?:(?:pytest\.)?mark\.skip|unittest\.skip)\s*(?:\(|$)`)
	pyDecoSkip    = regexp.MustCompile(`^@\s*skip\s*(?:\(|$)`)
	pyImportaSkip = regexp.MustCompile(`^from\s+unittest(?:\.case)?\s+import\b[^#]*\bskip\b`)
	pyFixture     = regexp.MustCompile(`^@\s*(?:pytest\.)?fixture\b`)
	pyParametrize = regexp.MustCompile(`^@\s*(?:pytest\.)?mark\.parametrize\s*\(`)
	pyMarca       = regexp.MustCompile(`^pytestmark\s*(?::[^=]+)?=`)
	pyMarcaSalta  = regexp.MustCompile(`\bmark\.skip\s*(?:[(\],)]|$)`)
	pyModuloSalta = regexp.MustCompile(`^(?:pytest\.skip\s*\(|raise\s+(?:unittest\.)?SkipTest\b)`)
	pySalta       = regexp.MustCompile(`\b(?:pytest\.skip|self\.skipTest)\s*\(|\braise\s+(?:unittest\.)?SkipTest\b`)
	pyRama        = regexp.MustCompile(`^(?:if|elif|else|for|while|except|case|match|def|class|async\s+(?:for|def))\b`)
	pyEnLinea     = regexp.MustCompile(`^(?:if|elif|else|for|while|except|case)\b|\s(?:if|and|or)\s|\blambda\b`)
	pyReturn      = regexp.MustCompile(`(?:^|:\s*)return\b`)
	pyVuelve      = regexp.MustCompile(`^\s*return(?:[ \t]+None)?[ \t]*(?:;|\n|$)`)
	pyDocstring   = regexp.MustCompile(`^\s*(?:[rRbBuUfF]{0,2}(?:""" *(?:\n *)*"""|''' *(?:\n *)*'''|" *"|' *')\s*)+`)
	pyNombre      = regexp.MustCompile(`^(\w+)\s*[,)]`)
	pyPorCada     = regexp.MustCompile(`\sfor\s`)
)

func init() {
	registrar(&lenguaje{
		nombre:   "python",
		es:       func(p string) bool { return pyRuta.MatchString(p) && path.Base(p) != "conftest.py" },
		sintaxis: sintaxis{linea: []string{"#"}, cadenas: []string{`"""`, `'''`, `"`, `'`}},
		leer:     leerPython,
		comprueba: regexp.MustCompile(`\bassert\b|\bassert(?:[A-Z]|_)\w*\s*\(|\bpytest\.(?:raises|warns|fail|deprecated_call)\b` +
			`|\bwith\s+(?:raises|warns)\s*\(|\bself\.fail\s*\(`),
		bucle: regexp.MustCompile(`\bfor\b`),
	})
}

// pyLinea es una línea lógica: las que siguen dentro de un paréntesis, una cadena o tras «\» son la misma.
type pyLinea struct {
	ini, fin, sangria int
	texto             string // limpio, sin sangría
}

func pyLineas(limpio string) (out []pyLinea) {
	ini, depth := 0, 0
	for i := 0; i <= len(limpio); i++ {
		if i < len(limpio) {
			switch c := limpio[i]; c {
			case '(', '[', '{':
				depth++
				continue
			case ')', ']', '}':
				depth = max(depth-1, 0)
				continue
			case '"', '\'':
				q, hasta := limpio[i:i+1], len(limpio)
				if t := strings.Repeat(q, 3); strings.HasPrefix(limpio[i:], t) {
					q = t
				} else if n := strings.IndexByte(limpio[i:], '\n'); n >= 0 {
					hasta = i + n
				}
				if j := strings.Index(limpio[min(i+len(q), hasta):hasta], q); j >= 0 {
					i += len(q) + j + len(q) - 1
				}
				continue
			case '\n':
				if depth > 0 || strings.HasSuffix(strings.TrimRight(limpio[ini:i], " \t\r"), `\`) {
					continue
				}
			default:
				continue
			}
		}
		line := limpio[ini:i]
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, pyLinea{ini: ini, fin: i, sangria: len(line) - len(strings.TrimLeft(line, " \t")), texto: t})
		}
		ini, depth = i+1, 0
	}
	return out
}

// pyAmbito es el módulo, una clase o una función.
type pyAmbito struct {
	padre                  *pyAmbito
	sangria, hijos         int // la de su cabecera y la de su cuerpo
	nombre                 string
	funcion, saltado, deco bool // deco: es una fixture, no una prueba
	casos                  int
	desde, hasta, linea    int
	primera, ultima        int // líneas lógicas del cuerpo
}

func leerPython(f fuente) (out lectura) {
	lineas := pyLineas(f.limpio)
	modulo := &pyAmbito{sangria: -1}
	pila := []*pyAmbito{modulo}
	var funciones []*pyAmbito
	var decos []pyLinea
	importaSkip := false
	for k, ln := range lineas {
		for len(pila) > 1 && ln.sangria <= pila[len(pila)-1].sangria {
			pila = pila[:len(pila)-1]
		}
		top := pila[len(pila)-1]
		for _, a := range pila {
			a.hasta, a.ultima = max(a.hasta, ln.fin), k+1
		}
		if top.hijos < 0 {
			top.hijos = ln.sangria
		}
		if strings.HasPrefix(ln.texto, "@") {
			decos = append(decos, ln)
			continue
		}
		if m := pyDef.FindStringSubmatch(ln.texto); m != nil {
			a := &pyAmbito{padre: top, sangria: ln.sangria, hijos: -1, funcion: m[1] == "def", nombre: m[2],
				linea: lineaDe(f.limpio, ln.ini), desde: pyDosPuntos(f.limpio, ln.ini, ln.fin), hasta: ln.fin,
				primera: k + 1, ultima: k + 1}
			for _, d := range decos {
				a.saltado = a.saltado || pyDecoSalta.MatchString(d.texto) || importaSkip && pyDecoSkip.MatchString(d.texto)
				a.deco = a.deco || pyFixture.MatchString(d.texto)
				if pyParametrize.MatchString(d.texto) {
					a.casos = sumaCasos(a.casos, pyParametros(f.limpio, d.ini+strings.IndexByte(f.limpio[d.ini:d.fin], '(')))
				}
			}
			if !top.funcion {
				if top != modulo {
					a.nombre = top.nombre + "." + a.nombre
				}
				if a.funcion {
					funciones = append(funciones, a)
				}
			} else {
				a.funcion = true // lo de dentro de una función es parte de ella
			}
			pila, decos = append(pila, a), nil
			continue
		}
		decos = nil
		importaSkip = importaSkip || pyImportaSkip.MatchString(ln.texto)
		if top.funcion || ln.sangria != max(top.hijos, 0) {
			continue
		}
		if pyMarca.MatchString(ln.texto) && pyMarcaSalta.MatchString(ln.texto) && !strings.Contains(ln.texto, " if ") {
			top.saltado = true
		}
		if top == modulo && pyModuloSalta.MatchString(ln.texto) {
			modulo.saltado = true
		}
	}
	for _, a := range funciones {
		corto := a.nombre[strings.LastIndexByte(a.nombre, '.')+1:]
		b := bloque{nombre: a.nombre, desde: a.desde, hasta: max(a.desde, a.hasta), linea: a.linea}
		if !strings.HasPrefix(corto, "test") || a.deco {
			b.nombre = corto
			out.ayudas = append(out.ayudas, b)
			continue
		}
		for s := a; s != nil; s = s.padre {
			b.saltada = b.saltada || s.saltado
			b.casos = sumaCasos(b.casos, s.casos)
		}
		b.saltada = b.saltada || pySaltaAlEntrar(f.limpio, b, lineas[a.primera:a.ultima])
		out.pruebas = append(out.pruebas, b)
	}
	return out
}

// pyDosPuntos es la posición siguiente a los dos puntos que acaban la cabecera.
func pyDosPuntos(limpio string, i, fin int) int {
	depth := 0
	for ; i < fin; i++ {
		switch limpio[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ':':
			if depth == 0 {
				return i + 1
			}
		}
	}
	return fin
}

// pySaltaAlEntrar dice si la prueba vuelve nada más entrar o se salta sin depender de nada.
func pySaltaAlEntrar(limpio string, b bloque, lineas []pyLinea) bool {
	cuerpo := limpio[b.desde:b.hasta]
	if pyVuelve.MatchString(pyDocstring.ReplaceAllString(cuerpo, "")) {
		return true
	}
	// En una sola línea, el cuerpo va tras la cabecera.
	if len(lineas) == 0 {
		return pySalta.MatchString(cuerpo) && !pyEnLinea.MatchString(strings.TrimSpace(cuerpo))
	}
	for i, ln := range lineas {
		if pySalta.MatchString(ln.texto) && !pyCondicional(lineas, i) {
			return true
		}
	}
	return false
}

// pyCondicional dice si la línea i depende de algo: un bloque que la envuelve o una vuelta anterior.
func pyCondicional(lineas []pyLinea, i int) bool {
	if pyEnLinea.MatchString(lineas[i].texto) {
		return true
	}
	nivel := lineas[i].sangria
	for _, ln := range slices.Backward(lineas[:i]) {
		if pyReturn.MatchString(ln.texto) {
			return true
		}
		if ln.sangria < nivel {
			nivel = ln.sangria
			if pyRama.MatchString(ln.texto) {
				return true
			}
		}
	}
	return false
}

// pyArgumentos da dónde empieza cada elemento de primer nivel de lo que abre en limpio[i].
func pyArgumentos(limpio string, i int) (out []int) {
	depth, nuevo := 0, true
	for j, fin := i+1, cierre(limpio, i)-1; j < fin; j++ {
		switch limpio[j] {
		case ' ', '\n', '\t', '\r':
			continue
		case ',':
			if depth == 0 {
				nuevo = true
				continue
			}
		}
		if nuevo {
			out, nuevo = append(out, j), false
		}
		switch limpio[j] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		}
	}
	return out
}

// pyParametros cuenta las filas del parametrize cuyo paréntesis abre en limpio[i]; casosSinCuenta si no se ven en el archivo.
func pyParametros(limpio string, i int) int {
	args := pyArgumentos(limpio, i)
	for n, p := range args {
		if resto, ok := strings.CutPrefix(limpio[p:], "argvalues"); ok {
			p = len(limpio) - len(strings.TrimLeft(resto, " \t\n="))
		} else if n != 1 {
			continue
		}
		return pyFilas(limpio, p, true)
	}
	return casosSinCuenta
}

func pyFilas(limpio string, p int, seguir bool) int {
	if p >= len(limpio) {
		return casosSinCuenta
	}
	if strings.IndexByte("([{", limpio[p]) >= 0 {
		// Una lista hecha con «for» no dice cuántas filas tiene.
		dentro := limpio[p+1 : max(p+1, cierre(limpio, p)-1)]
		if at := pyPorCada.FindStringIndex(dentro); at != nil && strings.Count(dentro[:at[0]], "(") == strings.Count(dentro[:at[0]], ")") {
			return casosSinCuenta
		}
		return elementos(limpio, p)
	}
	m := pyNombre.FindStringSubmatch(limpio[p:])
	if m == nil || !seguir {
		return casosSinCuenta
	}
	def := regexp.MustCompile(`(?m)^[ \t]*` + m[1] + `[ \t]*(?::[^=\n]+)?=[ \t]*[\[({]`).FindStringIndex(limpio)
	if def == nil {
		return casosSinCuenta
	}
	return pyFilas(limpio, def[1]-1, false)
}
