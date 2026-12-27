package debilitadas

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Swift: los métodos testX de XCTest y las funciones con @Test de swift-testing.

var (
	swiftRuta   = regexp.MustCompile(`((^|/)\w*Tests?/.*|Tests?|Spec)\.swift$`)
	swiftAnot   = regexp.MustCompile(`@([\w.]+)`)
	swiftEntre  = regexp.MustCompile(`^(?:\s|\b(?:public|private|fileprivate|internal|open|final|static|class|override|mutating|nonisolated|isolated|required|indirect)\b)*$`)
	swiftTipo   = regexp.MustCompile(`\b(class|struct|actor|enum|extension)\s+([\w.]+)`)
	swiftFunc   = regexp.MustCompile("\\bfunc\\s+(\\w+|`[^`\n]*`)\\s*(?:<[^>\n]*>)?\\s*(\\()")
	swiftOculta = regexp.MustCompile(`\b(?:private|fileprivate|static|class)\b`)
	swiftSalto  = regexp.MustCompile(`\bthrow\s+XCTSkip\s*\(|\bXCTSkipIf\s*\(\s*true\b|\bXCTSkipUnless\s*\(\s*false\b`)
	swiftApaga  = regexp.MustCompile(`\.disabled\b`)
	swiftSiHay  = regexp.MustCompile(`\bif\s*:`)
	swiftRango  = regexp.MustCompile(`^(\d+)\s*(\.\.\.|\.\.<)\s*(\d+)$`)
	swiftVar    = regexp.MustCompile(`^(?:\w+\.)*(\w+)$`)
)

func init() {
	registrar(&lenguaje{
		nombre: "swift",
		es:     swiftRuta.MatchString,
		limpia: func(src string) string { return famLimpiar(src, famSwift) },
		leer:   leerSwift,
		comprueba: regexp.MustCompile(`#(?:expect|require)\s*[({]|\bXCT(?:Assert\w*|Fail|Unwrap)\s*\(|\bIssue\.record\s*\(` +
			`|\b(?:assert|expect)(?:[A-Z]\w*)?\s*(?:<[^()\n]*>)?\s*\(`),
		fontaneria: regexp.MustCompile(`\bXCTAssertNoThrow\b|\bXCTAssertNil\(\s*\w*(?:err|Err|error|Error)\s*[,)]`),
		bucle:      famBucle,
	})
}

// swiftApagada dice si unos rasgos de @Test o @Suite traen un .disabled sin condición.
func swiftApagada(limpio string, anots []famAnot) bool {
	for _, a := range anots {
		if a.nombre != "Test" && a.nombre != "Suite" || a.args < 0 {
			continue
		}
		for _, r := range famArgs(limpio, a.args) {
			rasgo := limpio[r[0]:r[1]]
			// Con «if:» o con un cierre detrás depende de algo.
			if swiftApaga.MatchString(rasgo) && !swiftSiHay.MatchString(rasgo) && !strings.HasSuffix(rasgo, "}") {
				return true
			}
		}
	}
	return false
}

// swiftCasos cuenta los de «arguments:»: con varias colecciones se prueban todas las combinaciones.
func swiftCasos(limpio string, a famAnot) int {
	if a.args < 0 {
		return 0
	}
	total, dentro := 1, false
	for _, r := range famArgs(limpio, a.args) {
		if resto, ok := strings.CutPrefix(limpio[r[0]:r[1]], "arguments"); ok && strings.HasPrefix(strings.TrimSpace(resto), ":") {
			dentro = true
			r[0] = r[0] + strings.IndexByte(limpio[r[0]:r[1]], ':') + 1
			for r[0] < r[1] && (limpio[r[0]] == ' ' || limpio[r[0]] == '\n') {
				r[0]++
			}
		}
		if !dentro {
			continue
		}
		n := swiftFilas(limpio, r)
		if n < 0 {
			return n
		}
		total *= n
	}
	if !dentro {
		return 0
	}
	return total
}

func swiftFilas(limpio string, r [2]int) int {
	valor := limpio[r[0]:r[1]]
	switch {
	case strings.HasPrefix(valor, "[") && cierre(limpio, r[0]) == r[1]:
		return elementos(limpio, r[0])
	case strings.HasPrefix(valor, "zip("):
		// La más corta manda; si una no se sabe (-1), tampoco el total.
		n := math.MaxInt
		for _, x := range famArgs(limpio, r[0]+3) {
			n = min(n, swiftFilas(limpio, x))
		}
		return n
	}
	if m := swiftRango.FindStringSubmatch(valor); m != nil {
		a, _ := strconv.Atoi(m[1])
		b, _ := strconv.Atoi(m[3])
		if m[2] == "..." {
			b++
		}
		return max(0, b-a)
	}
	// Una lista con nombre del mismo archivo.
	if m := swiftVar.FindStringSubmatch(valor); m != nil {
		re := regexp.MustCompile(`\b(?:let|var)\s+` + m[1] + `\b[^=\n{]*=\s*(\[)`)
		if d := re.FindStringSubmatchIndex(limpio); d != nil {
			return elementos(limpio, d[2])
		}
	}
	return casosSinCuenta
}

func leerSwift(f fuente) (out lectura) {
	grupos := famAnotaciones(f.limpio, swiftAnot, swiftEntre)
	tipos := famTipos(f.limpio, swiftTipo, grupos, swiftEntre)
	for i := range tipos {
		tipos[i].saltada = swiftApagada(f.limpio, tipos[i].anots)
	}
	funcs := swiftFunc.FindAllStringSubmatchIndex(f.limpio, -1)
	// Un setUp que se salta sin condición salta todas las pruebas de su clase.
	for _, m := range funcs {
		if n := f.limpio[m[2]:m[3]]; n == "setUp" || n == "setUpWithError" {
			if desde, hasta, ok := famBloque(f.limpio, m[4], ""); ok && famSalta(f.limpio, desde, hasta, swiftSalto) {
				if t := famTipoDe(tipos, m[0]); t != nil {
					t.saltada = true
				}
			}
		}
	}
	for _, m := range funcs {
		nombre, paren := strings.Trim(f.orig[m[2]:m[3]], "`"), m[4]
		desde, hasta, ok := famBloque(f.limpio, paren, "")
		if !ok {
			continue
		}
		b := bloque{nombre: nombre, desde: desde, hasta: hasta, linea: lineaDe(f.limpio, m[0])}
		anots := famAntes(f.limpio, grupos, swiftEntre, m[0])
		i := slices.IndexFunc(anots, func(a famAnot) bool { return famBase(a.nombre) == "Test" })
		if i < 0 {
			t := famTipoDe(tipos, m[0])
			antes := f.limpio[strings.LastIndexAny(f.limpio[:m[0]], "\n{};")+1 : m[0]]
			if !strings.HasPrefix(nombre, "test") || t == nil || t.clase != "class" && t.clase != "extension" ||
				elementos(f.limpio, paren) > 0 || swiftOculta.MatchString(antes) {
				out.ayudas = append(out.ayudas, b)
				continue
			}
		} else {
			b.casos = swiftCasos(f.limpio, anots[i])
		}
		b.nombre = famNombre(tipos, m[0], nombre)
		b.saltada = famEnSaltada(tipos, m[0]) || swiftApagada(f.limpio, anots) || famSalta(f.limpio, desde, hasta, swiftSalto)
		out.pruebas = append(out.pruebas, b)
	}
	out.ayudas = famFuera(out.ayudas, out.pruebas)
	return out
}
