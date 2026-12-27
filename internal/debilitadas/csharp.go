package debilitadas

import (
	"regexp"
	"slices"
	"strings"
)

// C#: los métodos con [Fact], [Theory], [Test], [TestCase] o [TestMethod] (xUnit, NUnit, MSTest) de cualquier .cs.

var (
	csharpEntre  = regexp.MustCompile(`^(?:\s|\b(?:public|private|protected|internal|abstract|sealed|static|partial|unsafe|new|file|readonly)\b)*$`)
	csharpTipo   = regexp.MustCompile(`\b(class|struct|record\s+class|record\s+struct|record|interface)\s+(\w+)`)
	csharpAtrib  = regexp.MustCompile(`^(?:\w+\s*:\s*)?([A-Za-z_][\w.]*)\s*(\()?`)
	csharpMet    = regexp.MustCompile(`([\w>\]?]+)\s+(\w+)\s*(?:<[^<>()\n]*>)?\s*(\()`)
	csharpSalto  = regexp.MustCompile(`\bAssert\.(?:Ignore|Inconclusive|Skip)\s*\(`)
	csharpSkip   = regexp.MustCompile(`\bSkip\s*=\s*(?:[^n\s]|n[^u])`)
	csharpSinFil = regexp.MustCompile(`\b(?:Skip|Ignore|IgnoreReason)\s*=|\bExplicit\s*=\s*true\b`)
	csharpDePrue = regexp.MustCompile(`(?i)tests?\.cs$|specs?\.cs$|(^|/)[\w.-]*(tests?|specs?)/`)
)

func init() {
	registrar(&lenguaje{
		nombre: "csharp",
		es:     func(p string) bool { return strings.HasSuffix(p, ".cs") },
		limpia: func(src string) string { return famLimpiar(src, famCSharp) },
		leer:   leerCSharp,
		comprueba: regexp.MustCompile(`\b\w*Assert\.\w+\s*(?:<[^()\n]*>)?\s*\(` +
			`|\b(?:Assert|Verify)\w*\s*(?:<[^()\n]*>)?\s*\(` +
			`|\.Should\w*\s*(?:<[^()\n]*>)?\s*\(` +
			`|\.(?:Received|DidNotReceive)\w*\s*\(`),
		fontaneria: regexp.MustCompile(`\bAssert\.Multiple(?:Async)?\s*\(\s*(?:async\s*)?(?:\(\s*\)\s*=>)?\s*\{?\s*$`),
		bucle:      famBucle,
	})
}

// csharpGrupos halla los atributos: un [ al empezar una declaración o una sentencia, y los que le siguen.
func csharpGrupos(limpio string) (out []famGrupo) {
	ultimo := byte(';') // el último carácter que no es espacio
	for i := 0; i < len(limpio); i++ {
		c := limpio[i]
		if c == ' ' || c == '\n' || c == '\t' || c == '\r' {
			continue
		}
		sigue := c == '[' && len(out) > 0 && ultimo == ']' && strings.TrimSpace(limpio[out[len(out)-1].fin:i]) == ""
		if c != '[' || !sigue && strings.IndexByte("{};\xbf", ultimo) < 0 { // \xbf: el final de la marca UTF-8
			ultimo = c
			continue
		}
		var anots []famAnot
		for _, r := range famArgs(limpio, i) {
			m := csharpAtrib.FindStringSubmatchIndex(limpio[r[0]:r[1]])
			if m == nil {
				anots = nil
				break
			}
			a := famAnot{nombre: strings.TrimSuffix(famBase(limpio[r[0]+m[2]:r[0]+m[3]]), "Attribute"), pos: r[0], args: -1}
			if m[4] >= 0 {
				a.args = r[0] + m[4]
			}
			anots = append(anots, a)
		}
		if anots == nil {
			ultimo = c
			continue
		}
		fin := cierre(limpio, i)
		if sigue {
			out[len(out)-1].anots, out[len(out)-1].fin = append(out[len(out)-1].anots, anots...), fin
		} else {
			out = append(out, famGrupo{anots: anots, fin: fin})
		}
		i, ultimo = fin-1, ']'
	}
	return out
}

func csharpEsPrueba(n string) bool {
	switch n {
	case "Test", "TestCase", "TestCaseSource", "DataTestMethod":
		return true
	}
	return strings.HasSuffix(n, "Fact") || strings.HasSuffix(n, "Theory") || strings.HasSuffix(n, "TestMethod")
}

func csharpApagado(a famAnot) bool { return a.nombre == "Ignore" || a.nombre == "Explicit" }

func leerCSharp(f fuente) (out lectura) {
	grupos := csharpGrupos(f.limpio)
	tipos := famTipos(f.limpio, csharpTipo, grupos, csharpEntre)
	for i := range tipos {
		tipos[i].saltada = slices.ContainsFunc(tipos[i].anots, csharpApagado)
	}
	hechas := map[int]bool{}
	for _, g := range grupos {
		if !slices.ContainsFunc(g.anots, func(a famAnot) bool { return csharpEsPrueba(a.nombre) }) {
			continue
		}
		nombre, paren, ok := famFirma(f, g.fin)
		if !ok {
			continue
		}
		desde, hasta, ok := famBloque(f.limpio, paren, "=>")
		if !ok {
			continue
		}
		hechas[paren] = true
		b := bloque{nombre: famNombre(tipos, paren, nombre), desde: desde, hasta: hasta, linea: lineaDe(f.limpio, paren)}
		b.saltada = famEnSaltada(tipos, paren) || famSalta(f.limpio, desde, hasta, csharpSalto)
		filas, apagadas, ajenas := 0, 0, false
		for _, a := range g.anots {
			switch {
			case csharpApagado(a):
				b.saltada = true
			case a.nombre == "InlineData" || a.nombre == "TestCase" || a.nombre == "DataRow":
				if csharpSinFil.MatchString(a.texto(f.limpio)) {
					apagadas++
				} else {
					filas++
				}
			case strings.HasSuffix(a.nombre, "Data") || strings.HasSuffix(a.nombre, "DataSource") || a.nombre == "TestCaseSource":
				ajenas = true
			case csharpEsPrueba(a.nombre):
				b.saltada = b.saltada || csharpSkip.MatchString(a.texto(f.limpio))
			}
		}
		b.casos = filas
		if ajenas {
			b.casos = casosSinCuenta
		} else if filas == 0 && apagadas > 0 {
			b.saltada = true
		}
		out.pruebas = append(out.pruebas, b)
	}
	// En el código que no es de pruebas, sus funciones no son ayudas: quitar un Assert de ahí no debilita ninguna.
	if len(out.pruebas) == 0 && !csharpDePrue.MatchString(f.ruta) {
		return out
	}
	for _, m := range csharpMet.FindAllStringSubmatchIndex(f.limpio, -1) {
		switch f.limpio[m[2]:m[3]] {
		case "new", "return", "else", "throw", "case", "await":
			continue
		}
		nombre, paren := f.limpio[m[4]:m[5]], m[6]
		if famControl[nombre] || hechas[paren] {
			continue
		}
		if desde, hasta, ok := famBloque(f.limpio, paren, "=>"); ok {
			out.ayudas = append(out.ayudas, bloque{nombre: nombre, desde: desde, hasta: hasta, linea: lineaDe(f.limpio, paren)})
		}
	}
	out.ayudas = famFuera(out.ayudas, out.pruebas)
	return out
}
