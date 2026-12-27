package debilitadas

import (
	"regexp"
	"slices"
	"strings"
)

// Rust: las funciones con #[test] o sus variantes, en cualquier .rs: las pruebas van dentro del código.

var (
	rustAtrib  = regexp.MustCompile(`#(!?)\[`)
	rustNombre = regexp.MustCompile(`^\s*([\w:]+)`)
	rustEnTest = regexp.MustCompile(`^\s*cfg\s*\(\s*(?:test\b|all\s*\([^)]*\btest\b)`)
	rustNunca  = regexp.MustCompile(`^\s*cfg\s*\(\s*(?:any\s*\(\s*\)|FALSE)\s*\)`)
	rustEntre  = regexp.MustCompile(`^(?:\s|\bpub(?:\s*\([^)]*\))?|\b(?:const|async|unsafe|extern|default)\b|"[^"]*")*$`)
	rustMod    = regexp.MustCompile(`\bmod\s+(\w+)\s*(\{)`)
	rustImpl   = regexp.MustCompile(`\bimpl\b[^{};]*(\{)`)
	rustFn     = regexp.MustCompile(`\bfn\s+(\w+)\s*`)
	rustRuta   = regexp.MustCompile(`(^|/)tests/|(^|/)(tests?|test_\w+|\w+_tests?)\.rs$`)
)

func init() {
	registrar(&lenguaje{
		nombre: "rust",
		es:     func(p string) bool { return strings.HasSuffix(p, ".rs") },
		limpia: func(src string) string { return famLimpiar(src, famRust) },
		leer:   leerRust,
		// matches! solo no comprueba nada: cuenta el assert! que lo envuelve.
		comprueba:  regexp.MustCompile(`\b\w*assert\w*!?\s*[(\[{]|\b(?:panic|unreachable)!\s*[(\[{]|\bshould_panic\b`),
		fontaneria: regexp.MustCompile(`\bassert!\s*\(\s*\w+\.is_ok\(\s*\)`),
		bucle:      famBucle,
	})
}

// rustGrupo son los atributos seguidos de un elemento.
type rustGrupo struct {
	atribs     []rustAtributo
	desde, fin int
}

type rustAtributo struct {
	nombre, texto string // texto es lo de dentro de #[…], limpio
	pos           int
}

func rustGrupos(limpio string) (grupos []rustGrupo, internos []rustAtributo) {
	for _, m := range rustAtrib.FindAllStringSubmatchIndex(limpio, -1) {
		fin := cierre(limpio, m[1]-1)
		a := rustAtributo{texto: limpio[m[1]:max(m[1], fin-1)], pos: m[0]}
		if n := rustNombre.FindStringSubmatch(a.texto); n != nil {
			a.nombre = n[1]
		}
		if m[3] > m[2] {
			internos = append(internos, a)
			continue
		}
		if n := len(grupos); n > 0 && m[0] >= grupos[n-1].fin && strings.TrimSpace(limpio[grupos[n-1].fin:m[0]]) == "" {
			grupos[n-1].atribs, grupos[n-1].fin = append(grupos[n-1].atribs, a), fin
		} else {
			grupos = append(grupos, rustGrupo{atribs: []rustAtributo{a}, desde: m[0], fin: fin})
		}
	}
	return grupos, internos
}

// rustDe son los atributos del elemento cuya palabra clave está en pos.
func rustDe(limpio string, grupos []rustGrupo, pos int) []rustAtributo {
	i, _ := slices.BinarySearchFunc(grupos, pos+1, func(g rustGrupo, p int) int { return g.fin - p })
	if i > 0 && rustEntre.MatchString(limpio[grupos[i-1].fin:pos]) {
		return grupos[i-1].atribs
	}
	return nil
}

// rustZona es el cuerpo de un mod o un impl.
type rustZona struct {
	mod             string
	desde, hasta    int
	enTest, saltada bool
}

func rustMarcas(atribs []rustAtributo) (enTest, nunca bool) {
	for _, a := range atribs {
		enTest = enTest || rustEnTest.MatchString(a.texto)
		nunca = nunca || rustNunca.MatchString(a.texto)
	}
	return enTest, nunca
}

func rustEsPrueba(nombre string) bool {
	switch nombre[strings.LastIndexByte(nombre, ':')+1:] {
	case "test", "rstest", "test_case", "test_matrix", "wasm_bindgen_test", "quickcheck", "proptest":
		return true
	}
	return false
}

// rustParen salta los genéricos que siguen al nombre de una función y devuelve dónde abren sus parámetros, o -1.
func rustParen(limpio string, i int) int {
	if i < len(limpio) && limpio[i] == '<' {
		for depth := 0; i < len(limpio); i++ {
			switch limpio[i] {
			case '<':
				depth++
			case '>':
				if limpio[i-1] != '-' {
					depth--
				}
			case '(':
				i = cierre(limpio, i) - 1
			}
			if depth == 0 {
				break
			}
		}
		i++
		for i < len(limpio) && (limpio[i] == ' ' || limpio[i] == '\n') {
			i++
		}
	}
	if i < len(limpio) && limpio[i] == '(' {
		return i
	}
	return -1
}

func leerRust(f fuente) (out lectura) {
	grupos, internos := rustGrupos(f.limpio)
	var zonas []rustZona
	for _, m := range rustMod.FindAllStringSubmatchIndex(f.limpio, -1) {
		z := rustZona{mod: f.limpio[m[2]:m[3]], desde: m[4], hasta: cierre(f.limpio, m[4])}
		z.enTest, z.saltada = rustMarcas(rustDe(f.limpio, grupos, m[0]))
		zonas = append(zonas, z)
	}
	for _, m := range rustImpl.FindAllStringSubmatchIndex(f.limpio, -1) {
		z := rustZona{desde: m[2], hasta: cierre(f.limpio, m[2])}
		z.enTest, z.saltada = rustMarcas(rustDe(f.limpio, grupos, m[0]))
		zonas = append(zonas, z)
	}
	slices.SortStableFunc(zonas, func(a, b rustZona) int { return a.desde - b.desde })
	// Un #![cfg(…)] vale para el mod que lo contiene o para el archivo.
	archivo := rustZona{hasta: len(f.limpio), enTest: rustRuta.MatchString(f.ruta)}
	for _, a := range internos {
		z := &archivo
		for i := range zonas {
			if zonas[i].desde < a.pos && a.pos < zonas[i].hasta {
				z = &zonas[i]
			}
		}
		enTest, nunca := rustMarcas([]rustAtributo{a})
		z.enTest, z.saltada = z.enTest || enTest, z.saltada || nunca
	}
	for _, m := range rustFn.FindAllStringSubmatchIndex(f.limpio, -1) {
		paren := rustParen(f.limpio, m[1])
		if paren < 0 {
			continue
		}
		desde, hasta, ok := famBloque(f.limpio, paren, "")
		if !ok {
			continue
		}
		nombre := f.limpio[m[2]:m[3]]
		atribs := rustDe(f.limpio, grupos, m[0])
		enTest, saltada := rustMarcas(atribs)
		enTest, saltada = enTest || archivo.enTest, saltada || archivo.saltada
		var mods []string
		for _, z := range zonas {
			if z.desde < m[0] && m[0] < z.hasta {
				enTest, saltada = enTest || z.enTest, saltada || z.saltada
				if z.mod != "" && z.mod != "tests" && z.mod != "test" {
					mods = append(mods, z.mod)
				}
			}
		}
		b := bloque{nombre: nombre, desde: desde, hasta: hasta, linea: lineaDe(f.limpio, m[0])}
		if !slices.ContainsFunc(atribs, func(a rustAtributo) bool { return rustEsPrueba(a.nombre) }) {
			// El código de fuera de las pruebas no es ayuda: quitar un assert de ahí no debilita ninguna.
			if enTest {
				out.ayudas = append(out.ayudas, b)
			}
			continue
		}
		b.nombre = strings.Join(append(mods, nombre), "::")
		b.saltada = saltada || famVuelve.MatchString(f.limpio[desde:hasta])
		ajenos := false
		for _, a := range atribs {
			base := a.nombre[strings.LastIndexByte(a.nombre, ':')+1:]
			switch {
			case a.nombre == "ignore":
				b.saltada = true
			case base == "case" || strings.HasPrefix(a.nombre, "case::") || base == "test_case":
				b.casos++
			case base == "apply" || base == "test_matrix":
				ajenos = true
			case a.nombre == "should_panic":
				// Es una comprobación y va en un atributo: el cuerpo empieza en él para que cuente.
				b.desde = min(b.desde, a.pos)
			}
		}
		// #[values(…)] en los parámetros multiplica los casos.
		parametros := f.limpio[paren:cierre(f.limpio, paren)]
		for at := 0; ; {
			i := strings.Index(parametros[at:], "#[values(")
			if i < 0 {
				break
			}
			at += i + len("#[values(")
			b.casos = max(b.casos, 1) * elementos(f.limpio, paren+at-1)
		}
		if ajenos {
			b.casos = casosSinCuenta
		}
		out.pruebas = append(out.pruebas, b)
	}
	out.ayudas = famFuera(out.ayudas, out.pruebas)
	return out
}
