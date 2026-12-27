package debilitadas

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// JavaScript y TypeScript: jest, vitest, mocha, node:test, playwright y bun. El nombre de una prueba lleva delante los de
// los grupos que la envuelven. No se ejecuta nada: una tabla que no está escrita en el archivo no se cuenta.

var (
	jsRuta = regexp.MustCompile(`([._](test|spec|cy)|(^|/)(__tests__|tests?|e2e)/(.*/)?[^/]+)\.([cm][jt]s|[jt]sx?)$`)

	jsIdent = regexp.MustCompile(`[A-Za-z_$][\w$]*`)
	// «(algo ? it.skip : it)(…)» y «const maybe = algo ? it : it.skip».
	jsElige  = regexp.MustCompile(`\?\s*(it|test|describe)(?:\.skip)?\s*:\s*(?:it|test|describe)(?:\.skip)?\s*\)`)
	jsAlias  = regexp.MustCompile(`\b(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*(?:[^;{}]*?\?\s*(it|test|describe)(?:\.skip)?\s*:\s*(?:it|test|describe)(?:\.skip)?\b|(it|test|base)\.extend\b)`)
	jsPropia = regexp.MustCompile(`\bfunction\s+(it|test|context|suite|specify)\s*\(`)

	jsFunc   = regexp.MustCompile(`\bfunction\b\s*\*?\s*([A-Za-z_$][\w$]*)\s*(?:<[^(\n]*>)?\s*(\()`)
	jsFlecha = regexp.MustCompile(`\b(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*(?::[^=\n]*)?=\s*(?:async\b\s*)?(function\b[^({]*)?(?:<[^(\n]*>\s*)?(\(|[A-Za-z_$][\w$]*\s*=>)`)
	jsTabla  = regexp.MustCompile(`\b(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*(?::[^=\n]*)?=\s*([\[{])`)
	jsFor    = regexp.MustCompile(`\bfor\s*(?:await\s*)?(\()`)
	jsRepite = regexp.MustCompile(`\.\s*(?:forEach|map)\s*(\()`)
	jsObject = regexp.MustCompile(`^Object\s*\.\s*(?:entries|keys|values)\s*\(`)

	// Saltos dentro del cuerpo: mocha, node:test y vitest. Los de test.skip() salen de las llamadas.
	jsSalta       = regexp.MustCompile(`\b(?:this|t|ctx|context)\s*\.\s*(?:skip|todo)\s*(\()`)
	jsSaltaSuelto = regexp.MustCompile(`(?:^|[^.\w$])(skip\s*(\())`)
	jsPideSkip    = regexp.MustCompile(`\{[^{}]*\bskip\b[^{}]*\}`)
	jsOpcion      = regexp.MustCompile("\\b(skip|todo|only)\\s*:\\s*(?:true\\b|[\"'`])")
	jsVuelve      = regexp.MustCompile(`^return[ \t\r]*(;|\n|$)`)

	jsComillaEnPalabra = regexp.MustCompile(`[A-Za-z]'[A-Za-z]`)
)

var jsSintaxis = sintaxis{linea: []string{"//"}, bloque: [][2]string{{"/*", "*/"}}, cadenas: []string{`"`, `'`, "`"},
	plantillas: true, regex: true}

func init() {
	registrar(&lenguaje{
		nombre:   "js",
		es:       jsRuta.MatchString,
		sintaxis: jsSintaxis,
		limpia:   jsLimpio,
		leer:     leerJS,
		// «.should» vale solo: el formato puede dejarlo en otra línea que el «cy.get».
		comprueba: regexp.MustCompile(`\bexpect(?:\s*\.\s*(?:soft|poll|element|fail))?\s*(?:<[^()\n]*>)?\(` +
			`|\b(?:assert|expect|verify)[A-Z_]\w*\s*(?:<[^()\n]*>)?\(` +
			`|\bassert(?:\.\w+)*\s*(?:<[^()\n]*>)?\(` +
			`|\bt\.(?:is|not|deepEqual|notDeepEqual|like|true|false|truthy|falsy|throws|throwsAsync|notThrows|notThrowsAsync` +
			`|regex|notRegex|snapshot|pass|fail|equal|notEqual|strictEqual|same|notSame|ok|notOk|match|notMatch|error|rejects` +
			`|resolves|type|has|matchSnapshot|doesNotThrow)\(` +
			`|\.should\b`),
		fontaneria: regexp.MustCompile(`\bassert\.ifError\(|\bt\.error\(|\bexpect\((?:e|err|error)\)\.(?:toBeNull|toBeUndefined|toBeFalsy)\(`),
		bucle:      regexp.MustCompile(`\bfor\s*(?:await\s*)?\(|\.forEach\(`),
	})
}

// jsLimpio es limpiar más lo que en JSX y TypeScript lo confunde y desbalancea llaves: «<br />» no abre una expresión
// regular, el apóstrofo de «don't» no abre una cadena, «://» no es un comentario y tras «=>» sí cabe una expresión regular.
func jsLimpio(src string) string {
	tmp := []byte(src)
	var cambiados []int
	pon := func(i int, c byte) {
		tmp[i] = c
		cambiados = append(cambiados, i)
	}
	for i := 1; i+1 < len(src); i++ {
		switch {
		case src[i] == '/' && src[i+1] == '>' && (strings.IndexByte(" \t\n}\"'", src[i-1]) >= 0 || jsDeNombre(src[i-1])):
			pon(i, ' ')
		case src[i] == '=' && src[i+1] == '>':
			pon(i+1, '=')
		case src[i-1] == ':' && src[i] == '/' && src[i+1] == '/':
			pon(i, ' ')
			pon(i+1, ' ')
		}
	}
	for _, m := range jsComillaEnPalabra.FindAllStringIndex(src, -1) {
		pon(m[0]+1, ' ')
	}
	out := []byte(limpiar(string(tmp), jsSintaxis))
	for _, i := range cambiados {
		if out[i] == tmp[i] {
			out[i] = src[i]
		}
	}
	return string(out)
}

func jsDeNombre(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// jsArchivo es un archivo ya limpio con lo que se busca en él por nombre.
type jsArchivo struct {
	f      fuente
	s      string           // el texto limpio
	tablas map[string][]int // nombre -> dónde abre cada lista u objeto que se le asigna
}

// jsNodo es una prueba o un grupo.
type jsNodo struct {
	grupo         bool
	nombre        string
	pos, fin      int // de la llamada
	desde, hasta  int // de su cuerpo
	saltada, sola bool
	filas         []int // de cada .each; -1 si no se sabe
	pideSkip      bool  // su función recibe «skip»
	llaves        bool  // el cuerpo va entre llaves
	padre         *jsNodo
}

type jsVuelta struct{ desde, hasta, filas int }

// jsSalto es un «salta» escrito dentro de un cuerpo.
type jsSalto struct {
	pos  int
	args [][2]int
}

func leerJS(f fuente) (out lectura) {
	a := &jsArchivo{f: f, s: f.limpio, tablas: map[string][]int{}}
	for _, m := range jsTabla.FindAllStringSubmatchIndex(a.s, -1) {
		name := a.s[m[2]:m[3]]
		a.tablas[name] = append(a.tablas[name], m[4])
	}
	ayudas := a.ayudas()
	nodos, saltos := a.llamadas(ayudas)

	for _, m := range jsSalta.FindAllStringSubmatchIndex(a.s, -1) {
		// «context.skip('x')» declara un grupo pendiente: no salta al que lo envuelve.
		if args, _ := a.args(m[2]); !slices.ContainsFunc(nodos, func(n *jsNodo) bool { return n.pos == m[0] }) {
			saltos = append(saltos, jsSalto{m[0], args})
		}
	}
	for _, n := range nodos {
		if n.grupo {
			continue
		}
		if n.llaves && jsVuelve.MatchString(strings.TrimSpace(a.s[n.desde:n.hasta])) {
			n.saltada = true
		}
		if n.pideSkip {
			for _, m := range jsSaltaSuelto.FindAllStringSubmatchIndex(a.s[n.desde:n.hasta], -1) {
				args, _ := a.args(n.desde + m[4])
				saltos = append(saltos, jsSalto{n.desde + m[2], args})
			}
		}
	}
	fichero := false // un salto suelto en el archivo se las lleva todas
	for _, s := range saltos {
		if !a.siempre(s.args) {
			continue
		}
		var dentro *jsNodo
		for _, n := range nodos {
			if n.pos < s.pos && s.pos < n.fin {
				dentro = n // van en orden: la última es la más honda
			}
		}
		switch {
		case dentro != nil:
			dentro.saltada = dentro.saltada || !jsCondicional(a.s, dentro.desde, s.pos)
		case strings.Count(a.s[:s.pos], "{") == strings.Count(a.s[:s.pos], "}"):
			fichero = fichero || !jsCondicional(a.s, 0, s.pos)
		}
	}

	vueltas := a.vueltas()
	for _, n := range nodos {
		if n.grupo {
			continue
		}
		b := bloque{nombre: n.nombre, desde: n.desde, hasta: n.hasta, linea: lineaDe(a.s, n.pos), saltada: fichero}
		casos, hay := 1, false
		factor := func(k int) {
			hay = true
			if k < 0 || casos < 0 {
				casos = -1
			} else {
				casos *= k
			}
		}
		for x := n; x != nil; x = x.padre {
			if x != n {
				b.nombre = x.nombre + " > " + b.nombre
			}
			b.saltada, b.sola = b.saltada || x.saltada, b.sola || x.sola
			for _, k := range x.filas {
				factor(k)
			}
		}
		for _, v := range vueltas {
			if v.desde <= n.pos && n.pos < v.hasta {
				factor(v.filas)
			}
		}
		if hay {
			b.casos = casos
		}
		out.pruebas = append(out.pruebas, b)
	}
	// Una función declarada dentro de una prueba ya cuenta en ella.
	for _, h := range ayudas {
		if !slices.ContainsFunc(nodos, func(n *jsNodo) bool { return !n.grupo && n.pos < h.desde && h.desde < n.fin }) {
			out.ayudas = append(out.ayudas, h)
		}
	}
	return out
}

// ayudas son las funciones con nombre del archivo.
func (a *jsArchivo) ayudas() (out []bloque) {
	suma := func(name string, pos, desde, hasta int) {
		out = append(out, bloque{nombre: name, desde: desde, hasta: max(desde, hasta), linea: lineaDe(a.s, pos)})
	}
	for _, m := range jsFunc.FindAllStringSubmatchIndex(a.s, -1) {
		if i := a.llave(cierre(a.s, m[4])); i >= 0 {
			suma(a.s[m[2]:m[3]], m[0], i+1, cierre(a.s, i)-1)
		}
	}
	for _, m := range jsFlecha.FindAllStringSubmatchIndex(a.s, -1) {
		name := a.s[m[2]:m[3]]
		var i int
		switch {
		case m[4] >= 0: // function
			if a.s[m[6]] != '(' {
				continue
			}
			if i = a.llave(cierre(a.s, m[6])); i >= 0 {
				suma(name, m[0], i+1, cierre(a.s, i)-1)
			}
			continue
		case a.s[m[6]] == '(':
			// Tras los parámetros, el tipo que devuelve si lo dice, y la flecha.
			i = a.salta(cierre(a.s, m[6]))
			if i < len(a.s) && a.s[i] == ':' {
				if k := strings.Index(a.s[i:], "=>"); k >= 0 && !strings.ContainsAny(a.s[i:i+k], ";\n") {
					i += k
				}
			}
			if !strings.HasPrefix(a.s[i:], "=>") {
				continue
			}
			i += 2
		default:
			i = m[7]
		}
		i = a.salta(i)
		switch {
		case i >= len(a.s):
		case a.s[i] == '{':
			suma(name, m[0], i+1, cierre(a.s, i)-1)
		default:
			suma(name, m[0], i, a.sentencia(i))
		}
	}
	return out
}

// llave halla la que abre el cuerpo de una función tras sus parámetros, saltando las de su tipo; -1 si no hay.
func (a *jsArchivo) llave(i int) int {
	angulos := 0
	for ; i < len(a.s); i++ {
		switch a.s[i] {
		case '<':
			angulos++
		case '>':
			angulos--
		case '{':
			if angulos <= 0 {
				return i
			}
			i = cierre(a.s, i) - 1
		case ';', '}', ')':
			return -1
		}
	}
	return -1
}

// sentencia es dónde acaba la expresión que empieza en i.
func (a *jsArchivo) sentencia(i int) int {
	for ; i < len(a.s); i++ {
		switch a.s[i] {
		case '(', '[', '{':
			i = cierre(a.s, i) - 1
		case ';', ')', ']', '}':
			return i
		case '\n':
			if j := a.salta(i); j >= len(a.s) || a.s[j] != '.' {
				return i
			}
		}
	}
	return len(a.s)
}

func (a *jsArchivo) salta(i int) int {
	for i < len(a.s) && strings.IndexByte(" \t\r\n", a.s[i]) >= 0 {
		i++
	}
	return i
}

// generico salta los <…> de TypeScript que haya en i.
func (a *jsArchivo) generico(i int) int {
	i = a.salta(i)
	if i >= len(a.s) || a.s[i] != '<' {
		return i
	}
	depth := 0
	for j := i; j < len(a.s); j++ {
		switch a.s[j] {
		case '<':
			depth++
		case '>':
			if a.s[j-1] != '=' {
				if depth--; depth == 0 {
					return a.salta(j + 1)
				}
			}
		}
	}
	return i
}

// args parte por comas lo que hay dentro del paréntesis o corchete que abre en i; fin es la posición tras cerrarlo.
func (a *jsArchivo) args(i int) (out [][2]int, fin int) {
	fin = cierre(a.s, i)
	ini := i + 1
	corta := func(j int) {
		d, h := a.salta(ini), j
		for h > d && strings.IndexByte(" \t\r\n", a.s[h-1]) >= 0 {
			h--
		}
		if d < h {
			out = append(out, [2]int{d, h})
		}
		ini = j + 1
	}
	for j := i + 1; j < fin-1; j++ {
		switch a.s[j] {
		case '(', '[', '{':
			j = cierre(a.s, j) - 1
		case ',':
			corta(j)
		}
	}
	corta(max(i+1, fin-1))
	return out, fin
}

func (a *jsArchivo) texto(r [2]int) string { return a.s[r[0]:r[1]] }

func jsCadenaAbre(c byte) bool { return c == '"' || c == '\'' || c == '`' }

// siempre dice si un salto con esos argumentos salta sin condición: nada, el motivo o «true».
func (a *jsArchivo) siempre(args [][2]int) bool {
	return len(args) == 0 || a.texto(args[0]) == "true" || len(args) == 1 && jsCadenaAbre(a.s[args[0][0]])
}

var jsEscapes = strings.NewReplacer(`\'`, `'`, `\"`, `"`, "\\`", "`")

// titulo es lo que dice el primer argumento: el texto de la cadena, o la expresión tal cual.
func (a *jsArchivo) titulo(r [2]int) string {
	if q := a.s[r[0]]; jsCadenaAbre(q) && strings.IndexByte(a.s[r[0]+1:], q) == r[1]-r[0]-2 {
		t, _ := cadenaEn(a.f, r[0])
		return jsEscapes.Replace(t)
	}
	return normal(a.f.orig[r[0]:r[1]])
}

// flecha es la posición del «=>» de primer nivel de un argumento, o -1.
func (a *jsArchivo) flecha(r [2]int) int {
	for i := r[0]; i+1 < r[1]; i++ {
		switch a.s[i] {
		case '(', '[', '{':
			i = cierre(a.s, i) - 1
		case '=':
			if a.s[i+1] == '>' {
				return i
			}
		}
	}
	return -1
}

var jsFunction = regexp.MustCompile(`^(async\s+)?function\b`)

func (a *jsArchivo) esFuncion(r [2]int) bool {
	return a.flecha(r) >= 0 || jsFunction.MatchString(a.texto(r))
}

// cuerpo pone en n el de la función r; si es el nombre de una función del archivo, el de ella.
func (a *jsArchivo) cuerpo(n *jsNodo, r [2]int, ayudas []bloque) {
	n.desde, n.hasta = r[0], r[1]
	if i := a.flecha(r); i >= 0 {
		n.pideSkip = jsPideSkip.MatchString(a.s[r[0]:i])
		if i = a.salta(i + 2); i < r[1] {
			n.desde = i
			if a.s[i] == '{' {
				n.desde, n.hasta, n.llaves = i+1, max(i+1, cierre(a.s, i)-1), true
			}
		}
		return
	}
	if jsFunction.MatchString(a.texto(r)) {
		if p := strings.IndexByte(a.texto(r), '('); p >= 0 {
			if i := a.llave(cierre(a.s, r[0]+p)); i >= 0 {
				n.desde, n.hasta, n.llaves = i+1, max(i+1, cierre(a.s, i)-1), true
			}
		}
		return
	}
	if i := slices.IndexFunc(ayudas, func(h bloque) bool { return h.nombre == a.texto(r) }); i >= 0 {
		n.desde, n.hasta = ayudas[i].desde, ayudas[i].hasta
	}
}

var jsBases = map[string]string{
	"it": "it", "test": "test", "specify": "it", "xit": "it", "xtest": "it", "xspecify": "it", "fit": "it",
	"describe": "describe", "context": "describe", "suite": "describe", "xdescribe": "describe", "xcontext": "describe",
	"fdescribe": "describe", "itIf": "it", "itif": "it", "testIf": "test", "describeIf": "describe",
}

type jsInicio struct {
	nombre   string
	pos, fin int // del nombre
}

// llamadas halla las pruebas y los grupos, en orden, y los test.skip() que no declaran nada.
func (a *jsArchivo) llamadas(ayudas []bloque) (nodos []*jsNodo, saltos []jsSalto) {
	bases := map[string]string{}
	for k, v := range jsBases {
		bases[k] = v
	}
	for _, m := range jsAlias.FindAllStringSubmatch(a.s, -1) {
		bases[m[1]] = cmp.Or(m[2], "test")
	}
	for _, m := range jsPropia.FindAllStringSubmatch(a.s, -1) {
		delete(bases, m[1])
	}
	var inicios []jsInicio
	for _, m := range jsIdent.FindAllStringIndex(a.s, -1) {
		if bases[a.s[m[0]:m[1]]] == "" || m[0] > 0 && (a.s[m[0]-1] == '.' || jsDeNombre(a.s[m[0]-1])) {
			continue
		}
		inicios = append(inicios, jsInicio{a.s[m[0]:m[1]], m[0], m[1]})
	}
	for _, m := range jsElige.FindAllStringSubmatchIndex(a.s, -1) {
		inicios = append(inicios, jsInicio{a.s[m[2]:m[3]], m[0], m[1]})
	}
	slices.SortFunc(inicios, func(x, y jsInicio) int { return cmp.Compare(x.pos, y.pos) })

	var grupos []*jsNodo
	for _, in := range inicios {
		n := &jsNodo{pos: in.pos, grupo: bases[in.nombre] == "describe"}
		switch in.nombre {
		case "xit", "xtest", "xspecify", "xdescribe", "xcontext":
			n.saltada = true
		case "fit", "fdescribe":
			n.sola = true
		}
		salta := false // .skip, .fixme o .todo
		i := in.fin
		if strings.HasSuffix(in.nombre, "If") || in.nombre == "itif" {
			if i = a.salta(i); i >= len(a.s) || a.s[i] != '(' {
				continue
			}
			i = cierre(a.s, i)
		}
		abre := -1
	cadena:
		for i = a.salta(i); i < len(a.s); i = a.salta(i) {
			if a.s[i] != '.' {
				if i = a.generico(i); i < len(a.s) && a.s[i] == '(' {
					abre = i
				}
				break
			}
			m := jsIdent.FindStringIndex(a.s[a.salta(i+1):])
			if m == nil || m[0] != 0 {
				break
			}
			i = a.salta(i + 1)
			mod := a.s[i : i+m[1]]
			i += m[1]
			switch mod {
			case "only":
				n.sola = true
			case "skip", "todo", "fixme":
				salta = true
			case "describe":
				n.grupo = true
			case "concurrent", "sequential", "serial", "parallel", "shuffle", "failing", "fails":
			case "skipIf", "runIf", "todoIf", "if":
				if i = a.salta(i); i >= len(a.s) || a.s[i] != '(' {
					break cadena
				}
				i = cierre(a.s, i)
			case "each", "for":
				i = a.generico(i)
				switch {
				case i < len(a.s) && a.s[i] == '(':
					args, fin := a.args(i)
					k := -1
					if len(args) > 0 {
						k = a.filas(args[0], 0)
					}
					n.filas, i = append(n.filas, k), fin
				case i < len(a.s) && a.s[i] == '`':
					fin := strings.IndexByte(a.s[i+1:], '`')
					if fin < 0 {
						break cadena
					}
					n.filas = append(n.filas, jsFilasPlantilla(a.f.orig[i+1:i+1+fin]))
					i += fin + 2
				default:
					break cadena
				}
			default:
				break cadena
			}
		}
		if abre < 0 {
			continue
		}
		args, fin := a.args(abre)
		n.fin = fin
		for len(grupos) > 0 && grupos[len(grupos)-1].fin <= n.pos {
			grupos = grupos[:len(grupos)-1]
		}
		if len(grupos) > 0 {
			n.padre = grupos[len(grupos)-1]
		}
		dentroDePrueba := len(nodos) > 0 && !nodos[len(nodos)-1].grupo && n.pos < nodos[len(nodos)-1].fin
		literal := len(args) > 0 && jsCadenaAbre(a.s[args[0][0]])
		conFuncion := len(args) > 1 && slices.ContainsFunc(args[1:], a.esFuncion)
		// Declara una prueba si trae título, o algo que hace de título y una función.
		declara := literal && !(dentroDePrueba && len(args) == 1) ||
			len(args) > 1 && !a.esFuncion(args[0]) && (conFuncion || jsIdent.FindString(a.texto(args[1])) == a.texto(args[1]) && jsIdent.FindString(a.texto(args[0])) == a.texto(args[0]) && a.texto(args[0]) != "true")
		if !declara {
			if salta && !n.grupo {
				saltos = append(saltos, jsSalto{n.pos, args})
			}
			continue
		}
		n.nombre = a.titulo(args[0])
		n.desde, n.hasta = fin-1, fin-1
		funcion := -1
		for k := 1; k < len(args); k++ {
			if a.esFuncion(args[k]) {
				funcion = k
				break
			}
		}
		for k := 1; k < len(args); k++ {
			if k == funcion || a.s[args[k][0]] != '{' {
				continue
			}
			for _, m := range jsOpcion.FindAllStringSubmatch(a.texto(args[k]), -1) {
				if m[1] == "only" {
					n.sola = true
				} else {
					salta = true
				}
			}
		}
		if funcion < 0 { // envuelta o dada por su nombre
			funcion = slices.IndexFunc(args[1:min(len(args), 3)], func(r [2]int) bool { return a.s[r[0]] != '{' }) + 1
		}
		if funcion > 0 {
			a.cuerpo(n, args[funcion], ayudas)
		}
		// Sin función queda pendiente; «.skip» dentro de un if no es saltarla.
		desde := 0
		if n.padre != nil {
			desde = n.padre.desde
		}
		condicional := jsCondicional(a.s, desde, n.pos)
		if len(args) == 1 && !n.grupo {
			salta = true
		}
		n.saltada = (n.saltada || salta) && !condicional
		nodos = append(nodos, n)
		if n.grupo {
			grupos = append(grupos, n)
		}
	}
	return nodos, saltos
}

// jsFilasPlantilla cuenta las de it.each`…`: cada línea tras la cabecera.
func jsFilasPlantilla(t string) int {
	n := 0
	for line := range strings.SplitSeq(t, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "//") {
			n++
		}
	}
	return max(n-1, 0)
}

// filas cuenta los casos de una lista escrita en r, o de la que se llama así en el archivo; -1 si no se sabe.
func (a *jsArchivo) filas(r [2]int, hondo int) int {
	if r[0] >= r[1] || hondo > 5 {
		return -1
	}
	t := a.texto(r)
	switch c := t[0]; {
	case c == '(' && cierre(a.s, r[0]) == r[1]:
		if args, _ := a.args(r[0]); len(args) == 1 {
			return a.filas(args[0], hondo+1)
		}
	case c == '[' || c == '{':
		args, fin := a.args(r[0])
		if resto := strings.TrimSpace(a.s[fin:max(fin, r[1])]); resto != "" && !strings.HasPrefix(resto, "as ") && !strings.HasPrefix(resto, "satisfies ") {
			return -1
		}
		n := 0
		for _, e := range args {
			if !strings.HasPrefix(a.texto(e), "...") {
				n++
				continue
			}
			k := a.filas([2]int{e[0] + 3, e[1]}, hondo+1)
			if k < 0 {
				return -1
			}
			n += k
		}
		return n
	case jsObject.MatchString(t):
		p := r[0] + strings.IndexByte(t, '(')
		if args, fin := a.args(p); fin == r[1] && len(args) == 1 {
			return a.filas(args[0], hondo+1)
		}
	default:
		name := strings.TrimSpace(strings.TrimSuffix(t, "as const"))
		donde := a.tablas[name]
		if len(donde) == 0 {
			return -1
		}
		i := donde[0] // la última antes de usarla
		for _, d := range donde {
			if d < r[0] {
				i = d
			}
		}
		return a.filas([2]int{i, cierre(a.s, i)}, hondo+1)
	}
	return -1
}

// vueltas son los for…of y forEach, con las veces que repiten.
func (a *jsArchivo) vueltas() (out []jsVuelta) {
	for _, m := range jsFor.FindAllStringSubmatchIndex(a.s, -1) {
		fin := cierre(a.s, m[2])
		v := jsVuelta{desde: a.salta(fin), filas: -1}
		if v.desde >= len(a.s) {
			continue
		}
		if a.s[v.desde] == '{' {
			v.hasta = cierre(a.s, v.desde)
		} else {
			v.hasta = a.sentencia(v.desde)
		}
		for _, p := range jsIdent.FindAllStringIndex(a.s[m[2]:fin], -1) {
			if a.s[m[2]+p[0]:m[2]+p[1]] == "of" {
				d, h := a.salta(m[2]+p[1]), fin-1
				v.filas = a.filas([2]int{d, d + len(strings.TrimRight(a.s[d:max(d, h)], " \t\r\n"))}, 0)
				break
			}
		}
		out = append(out, v)
	}
	for _, m := range jsRepite.FindAllStringSubmatchIndex(a.s, -1) {
		out = append(out, jsVuelta{desde: m[2], hasta: cierre(a.s, m[2]), filas: a.receptor(m[0])})
	}
	return out
}

// receptor cuenta lo que hay antes del punto de un .forEach.
func (a *jsArchivo) receptor(punto int) int {
	j := jsAtras(a.s, punto)
	if j < 0 {
		return -1
	}
	k := j
	switch {
	case a.s[j] == ']':
		if k = jsAbre(a.s, j); k < 0 {
			return -1
		}
		if p := jsAtras(a.s, k); p >= 0 && (jsDeNombre(a.s[p]) || a.s[p] == ')' || a.s[p] == ']') {
			return -1 // un índice, no una lista
		}
	case a.s[j] == ')':
		if k = jsAbre(a.s, j); k < 0 {
			return -1
		}
		if w, i := jsPalabra(a.s, k); w == "entries" || w == "keys" || w == "values" {
			if p := jsAtras(a.s, i); p >= 0 && a.s[p] == '.' {
				_, k = jsPalabra(a.s, p)
			}
		}
	default:
		var w string
		if w, k = jsPalabra(a.s, j+1); w == "" || k > 0 && a.s[k-1] == '.' {
			return -1
		}
	}
	return a.filas([2]int{k, j + 1}, 0)
}

// jsAtras es la posición de lo último que no es espacio antes de i, o -1.
func jsAtras(s string, i int) int {
	for i--; i >= 0 && strings.IndexByte(" \t\r\n", s[i]) >= 0; i-- {
	}
	return i
}

// jsPalabra es el nombre que acaba antes de i, y dónde empieza.
func jsPalabra(s string, i int) (string, int) {
	j := jsAtras(s, i)
	k := j
	for k >= 0 && jsDeNombre(s[k]) {
		k--
	}
	return s[k+1 : j+1], k + 1
}

// jsAbre es la posición del que abre lo que cierra s[i], o -1.
func jsAbre(s string, i int) int {
	depth := 0
	for ; i >= 0; i-- {
		switch s[i] {
		case ')', ']', '}':
			depth++
		case '(', '[', '{':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// jsRama dice si lo que sigue a s[:i] solo corre a veces: tras «if (…)», «else» o «catch».
func jsRama(s string, i int) bool {
	j := jsAtras(s, i)
	if j < 0 {
		return false
	}
	if s[j] == ')' {
		k := jsAbre(s, j)
		if k < 0 {
			return false
		}
		w, _ := jsPalabra(s, k)
		return w == "if" || w == "switch" || w == "while" || w == "catch"
	}
	w, _ := jsPalabra(s, i)
	return w == "else" || w == "catch"
}

// jsCondicional es condicional para JavaScript: la condición puede ocupar varias líneas.
func jsCondicional(s string, desde, pos int) bool {
	var abiertas []int
	for i := desde; i < pos; i++ {
		switch s[i] {
		case '{':
			abiertas = append(abiertas, i)
		case '}':
			if len(abiertas) > 0 {
				abiertas = abiertas[:len(abiertas)-1]
			}
		}
	}
	if slices.ContainsFunc(abiertas, func(i int) bool { return jsRama(s, i) }) {
		return true
	}
	if w, i := jsPalabra(s, pos); w == "await" || w == "return" {
		pos = i
	}
	j := jsAtras(s, pos)
	return j >= 0 && (strings.IndexByte("&|?:", s[j]) >= 0 || jsRama(s, pos))
}
