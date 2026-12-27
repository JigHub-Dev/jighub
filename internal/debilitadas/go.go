package debilitadas

import (
	"regexp"
	"strings"
)

// Go: las funciones Test y Fuzz de los archivos _test.go, sueltas o métodos de una suite.

var (
	goFunc   = regexp.MustCompile(`(?m)^func\s*(?:\(\s*\w*\s*\*?(\w+)[^)]*\))?\s*(\w+)\s*(\()`)
	goTest   = regexp.MustCompile(`^(Test|Fuzz)($|[^a-z])`)
	goSkip   = regexp.MustCompile(`\b\w+\.(Skip|Skipf|SkipNow)\s*\(`)
	goTabla  = regexp.MustCompile(`(?:\[\]|\bmap\[[^\]\n]*\])\s*(?:struct\s*\{[^{}]*\}|\*?[\w.]+)?\s*\{`)
	goBucle  = regexp.MustCompile(`\bfor\b`)
	goAsigna = regexp.MustCompile(`(\w+)\s*:?=\s*$`)
	goFuera  = regexp.MustCompile(`(?m)^//go:build\s+(ignore|never)\b`)
)

func init() {
	s := comoC
	s.cadenas, s.crudas = []string{`"`, `'`, "`"}, []string{"`"}
	registrar(&lenguaje{
		nombre:   "go",
		es:       func(p string) bool { return strings.HasSuffix(p, "_test.go") },
		sintaxis: s,
		leer:     leerGo,
		comprueba: regexp.MustCompile(`\b(?:t|b|tb|f)\.(?:Error|Errorf|Fatal|Fatalf|Fail|FailNow)\(|\b(?:assert|require)\.\w+\(` +
			`|\b(?:s|suite)\.(?:Equal|NotEqual|NoError|Error|True|False|Len|Contains|Nil|NotNil|Empty)\w*\(` +
			`|\b(?:[Aa]ssert|[Ee]xpect|[Cc]heck|[Vv]erify)\w*\(`),
		fontaneria: regexp.MustCompile(`\.Fatalf?\((?:[^()]*,)?\s*err\)\s*$`),
		bucle:      goBucle,
	})
}

// goCasos cuenta las filas de las tablas escritas en la prueba. Con un bucle y ninguna a la vista (un contador, una variable
// de fuera) no se pueden contar.
func goCasos(f fuente, b bloque) (n int) {
	cuerpo := f.limpio[b.desde:b.hasta]
	if !goBucle.MatchString(cuerpo) {
		return 0
	}
	recorre := strings.Contains(cuerpo, "range ")
	tablas := 0
	for _, t := range goTabla.FindAllStringIndex(cuerpo, -1) {
		// Una lista a la que se le añade después no es la tabla de casos.
		if m := goAsigna.FindStringSubmatch(cuerpo[:t[0]]); m != nil && strings.Contains(cuerpo, "append("+m[1]+",") {
			continue
		}
		tablas++
		n += elementos(f.limpio, b.desde+t[1]-1)
	}
	if tablas == 0 || !recorre {
		return casosSinCuenta
	}
	return n
}

func leerGo(f fuente) (out lectura) {
	fuera := goFuera.MatchString(f.orig)
	for _, m := range goFunc.FindAllStringSubmatchIndex(f.limpio, -1) {
		name := f.limpio[m[4]:m[5]]
		// Los paréntesis de los parámetros y de lo que devuelve, y después el cuerpo.
		i := cierre(f.limpio, m[6])
		for i < len(f.limpio) && f.limpio[i] != '{' && f.limpio[i] != '\n' {
			if f.limpio[i] == '(' {
				i = cierre(f.limpio, i)
				continue
			}
			i++
		}
		if i >= len(f.limpio) || f.limpio[i] != '{' {
			continue
		}
		b := bloque{nombre: name, desde: i + 1, hasta: max(i+1, cierre(f.limpio, i)-1), linea: lineaDe(f.limpio, m[0])}
		if !goTest.MatchString(name) || name == "TestMain" {
			out.ayudas = append(out.ayudas, b)
			continue
		}
		if m[2] >= 0 {
			b.nombre = f.limpio[m[2]:m[3]] + "." + name
		}
		cuerpo := f.limpio[b.desde:b.hasta]
		first := strings.TrimSpace(cuerpo)
		b.saltada = fuera || first == "return" || strings.HasPrefix(first, "return\n")
		for _, s := range goSkip.FindAllStringIndex(cuerpo, -1) {
			b.saltada = b.saltada || !condicional(f.limpio, b.desde, b.desde+s[0])
		}
		b.casos = goCasos(f, b)
		out.pruebas = append(out.pruebas, b)
	}
	return out
}
