package debilitadas

import (
	"regexp"
	"slices"
	"strings"
)

// PHP: los métodos de PHPUnit (test*, #[Test], @test) y las llamadas test()/it() de Pest. Aquí se limpia de nuevo porque
// sus cadenas ocupan varias líneas y tienen heredocs.

var (
	phpRuta      = regexp.MustCompile(`Test\.php$|(^|/)[Tt]ests/.*\.php$`)
	phpClase     = regexp.MustCompile(`\b(?:class|trait)\s+(\w+)[^;{]*\{`)
	phpFuncion   = regexp.MustCompile(`\bfunction\s*&?\s*(\w+)\s*(\()`)
	phpPest      = regexp.MustCompile(`\b(test|it|describe|dataset)\s*(\()`)
	phpCadena    = regexp.MustCompile(`^->\s*(\w+)\s*`)
	phpSalta     = regexp.MustCompile(`\bmarkTest(?:Skipped|Incomplete)\s*\(`)
	phpRama      = regexp.MustCompile(`\b(?:if|elseif|else|switch|match|case|for|foreach|while|catch|function|fn|or|and)\b|\|\||&&|\?`)
	phpReturn    = regexp.MustCompile(`\breturn\b`)
	phpVuelve    = regexp.MustCompile(`^\s*return\s*;`)
	phpDoc       = regexp.MustCompile(`(?s)/\*\*.*?\*/`)
	phpArroba    = regexp.MustCompile(`(?:/\*\*|\n\s*\*)\s*@test\b`)
	phpProveedor = regexp.MustCompile(`@dataProvider\s+(\w+)`)
	phpTestWith  = regexp.MustCompile(`(?s)@testWith((?:\s*\*?\s*\[[^\n]*)+)`)
	phpFilaDoc   = regexp.MustCompile(`(?:@testWith|\n)\s*\*?\s*\[`)
	phpAtributo  = regexp.MustCompile(`^\\?(?:\w+\\)*(\w+)\s*`)
	phpCierre    = regexp.MustCompile(`^(?:static\s+)?(function|fn)\b`)
	phpFija      = regexp.MustCompile(`^(?:message\s*:|["']|true\b|\))`)
	phpYield     = regexp.MustCompile(`\byield(\s+from)?\b`)
	phpLazo      = regexp.MustCompile(`\b(?:for|foreach|while)\b`)
)

func init() {
	// «#» comenta, pero «#[» abre un atributo.
	comentarios := []string{"//", "#\n", "#\r", "#\t"}
	for c := byte(' '); c <= '~'; c++ {
		if c != '[' {
			comentarios = append(comentarios, "#"+string(c))
		}
	}
	registrar(&lenguaje{
		nombre:   "php",
		es:       phpRuta.MatchString,
		sintaxis: sintaxis{linea: comentarios, bloque: [][2]string{{"/*", "*/"}}, cadenas: []string{`"`, `'`}},
		leer:     leerPHP,
		comprueba: regexp.MustCompile(`\bassert\w*\s*\(|->to(?:Be\w*|Equal\w*|Contain\w*|Have\w*|Match\w*|Throw|Start\w*|End\w*)\s*\(` +
			`|\bexpect(?:Exception|Output|NotToPerform)\w*\s*\(|->(?:expects|throws)\s*\(` +
			`|->should(?:Receive|HaveReceived|NotReceive|NotHaveReceived)\s*\(|\bfail\s*\(`),
		bucle: regexp.MustCompile(`\b(?:for|foreach|while|array_map)\b|->each\b`),
	})
}

// phpGrupo es un describe() de Pest: lo suyo vale para las pruebas de dentro.
type phpGrupo struct {
	desde, hasta  int
	nombre        string
	saltada, sola bool
	casos         int
}

func leerPHP(core fuente) (out lectura) {
	f := fuente{ruta: core.ruta, orig: core.orig, limpio: phpLimpia(core.orig)}
	leerPHPUnit(f, &out)
	leerPest(f, &out)
	return out
}

func leerPHPUnit(f fuente, out *lectura) {
	l := f.limpio
	type clase struct {
		desde, hasta int
		nombre       string
	}
	var clases []clase
	for _, m := range phpClase.FindAllStringSubmatchIndex(l, -1) {
		clases = append(clases, clase{m[1] - 1, cierre(l, m[1]-1), l[m[2]:m[3]]})
	}
	type metodo struct {
		bloque
		corto       string
		prueba      bool
		proveedores []string
	}
	var metodos []metodo
	fuera := 0 // hasta dónde llega la función anterior: lo de dentro es parte de ella
	for _, m := range phpFuncion.FindAllStringSubmatchIndex(l, -1) {
		if m[0] < fuera {
			continue
		}
		i := cierre(l, m[4])
		for i < len(l) && l[i] != '{' && l[i] != ';' {
			i++
		}
		if i >= len(l) || l[i] != '{' {
			continue
		}
		fuera = cierre(l, i)
		x := metodo{corto: l[m[2]:m[3]]}
		x.bloque = bloque{nombre: x.corto, desde: i + 1, hasta: max(i+1, fuera-1), linea: lineaDe(l, m[0])}
		var en *clase
		for n := range clases {
			if clases[n].desde < m[0] && m[0] < clases[n].hasta {
				en = &clases[n]
			}
		}
		if en != nil {
			ini := strings.LastIndexAny(l[:m[0]], ";{}") + 1
			cabecera := l[ini:m[0]]
			x.prueba = strings.HasPrefix(x.corto, "test") && !strings.Contains(cabecera, "private") &&
				!strings.Contains(cabecera, "protected")
			for _, doc := range phpDoc.FindAllString(f.orig[ini:m[0]], -1) {
				x.prueba = x.prueba || phpArroba.MatchString(doc)
				for _, p := range phpProveedor.FindAllStringSubmatch(doc, -1) {
					x.proveedores = append(x.proveedores, p[1])
				}
				for _, t := range phpTestWith.FindAllString(doc, -1) {
					x.casos += len(phpFilaDoc.FindAllString(t, -1))
				}
			}
			for at := ini; ; {
				n := strings.Index(l[at:m[0]], "#[")
				if n < 0 {
					break
				}
				abre := at + n + 1
				for _, p := range pyArgumentos(l, abre) {
					a := phpAtributo.FindStringSubmatch(l[p:])
					if a == nil {
						continue
					}
					switch a[1] {
					case "Test":
						x.prueba = true
					case "TestWith", "TestWithJson":
						x.casos++
					case "DataProvider":
						if j := p + len(a[0]); j < len(l) && l[j] == '(' {
							if nombre, ok := cadenaEn(f, j+1+len(l[j+1:])-len(strings.TrimLeft(l[j+1:], " \n\t"))); ok {
								x.proveedores = append(x.proveedores, nombre)
							}
						}
					}
				}
				at = cierre(l, abre)
			}
			if x.prueba {
				x.nombre = en.nombre + "." + x.corto
			}
		}
		metodos = append(metodos, x)
	}
	proveedores := map[string]int{}
	for _, x := range metodos {
		for _, p := range x.proveedores {
			proveedores[p] = casosSinCuenta
		}
	}
	for _, x := range metodos {
		if _, ok := proveedores[x.corto]; ok {
			proveedores[x.corto] = phpFilas(l, x.desde, x.hasta)
		}
	}
	for _, x := range metodos {
		if _, ok := proveedores[x.corto]; ok || !x.prueba {
			x.nombre = x.corto
			out.ayudas = append(out.ayudas, x.bloque)
			continue
		}
		b := x.bloque
		for _, p := range x.proveedores {
			n, ok := proveedores[p]
			if !ok {
				n = casosSinCuenta
			}
			b.casos = sumaCasos(b.casos, n)
		}
		b.saltada = phpSaltaAlEntrar(l, b.desde, b.hasta)
		out.pruebas = append(out.pruebas, b)
	}
}

// phpFilas cuenta las de un proveedor de datos: su lista devuelta o sus yield; 0 si no se ven.
func phpFilas(l string, desde, hasta int) (n int) {
	cuerpo := l[desde:hasta]
	if yields := phpYield.FindAllStringSubmatchIndex(cuerpo, -1); yields != nil {
		if phpLazo.MatchString(cuerpo) {
			return casosSinCuenta
		}
		for _, y := range yields {
			if y[2] < 0 {
				n++
			} else {
				n += phpLista(l, desde+y[1])
			}
		}
		return n
	}
	if r := phpReturn.FindAllStringIndex(cuerpo, -1); len(r) == 1 {
		return phpLista(l, desde+r[0][1])
	}
	return casosSinCuenta
}

// phpLista cuenta los elementos del «[…]» o «array(…)» que empieza en i.
func phpLista(l string, i int) int {
	for i < len(l) && strings.IndexByte(" \n\t\r", l[i]) >= 0 {
		i++
	}
	if strings.HasPrefix(l[i:], "array") {
		i += len("array")
	}
	if i >= len(l) || l[i] != '[' && l[i] != '(' {
		return casosSinCuenta
	}
	return elementos(l, i)
}

// phpSaltaAlEntrar dice si el cuerpo vuelve nada más entrar o se marca saltado sin depender de nada.
func phpSaltaAlEntrar(l string, desde, hasta int) bool {
	if phpVuelve.MatchString(l[desde:hasta]) {
		return true
	}
	for _, s := range phpSalta.FindAllStringIndex(l[desde:hasta], -1) {
		if !phpCondicional(l, desde, desde+s[0]) {
			return true
		}
	}
	return false
}

// phpCondicional dice si pos depende de algo: un bloque o una sentencia con condición, o una vuelta anterior.
func phpCondicional(l string, desde, pos int) bool {
	if phpReturn.MatchString(l[desde:pos]) {
		return true
	}
	var abiertas []bool
	cabecera, parens := desde, 0
	for i := desde; i < pos; i++ {
		switch l[i] {
		case '(', '[':
			parens++
		case ')', ']':
			parens--
		case '{':
			abiertas = append(abiertas, phpRama.MatchString(l[cabecera:i]))
			cabecera = i + 1
		case '}':
			if len(abiertas) > 0 {
				abiertas = abiertas[:len(abiertas)-1]
			}
			cabecera = i + 1
		case ';':
			if parens == 0 {
				cabecera = i + 1
			}
		}
	}
	return slices.Contains(abiertas, true) || phpRama.MatchString(l[cabecera:pos])
}

func leerPest(f fuente, out *lectura) {
	l := f.limpio
	conjuntos := map[string]int{}
	var grupos []phpGrupo
	var llamadas [][]int
	for _, m := range phpPest.FindAllStringSubmatchIndex(l, -1) {
		// Solo al empezar una sentencia: ni «->it(» ni «function test(».
		antes := strings.TrimRight(l[:m[0]], " \t\r\n")
		if antes != "" && !strings.HasSuffix(antes, "<?php") && strings.IndexByte(";{}", antes[len(antes)-1]) < 0 {
			continue
		}
		if l[m[2]:m[3]] != "dataset" {
			llamadas = append(llamadas, m)
			continue
		}
		if args := pyArgumentos(l, m[4]); len(args) > 1 {
			if nombre, ok := cadenaEn(f, args[0]); ok {
				conjuntos[nombre] = phpLista(l, args[1])
			}
		}
	}
	for _, m := range llamadas {
		palabra := l[m[2]:m[3]]
		args := pyArgumentos(l, m[4])
		if len(args) == 0 {
			continue
		}
		fin := cierre(l, m[4])
		nombre, ok := cadenaEn(f, args[0])
		if !ok {
			nombre = normal(f.orig[args[0]:max(args[0], fin-1)])
		}
		if palabra == "it" {
			nombre = "it " + nombre
		}

		// El cuerpo de la función, si la hay.
		desde, hasta := -1, -1
		if len(args) > 1 {
			if c := phpCierre.FindStringSubmatch(l[args[1]:]); c != nil && c[1] == "function" {
				i := args[1] + len(c[0])
				for i < fin && l[i] != '{' {
					if l[i] == '(' {
						i = cierre(l, i)
						continue
					}
					i++
				}
				if i < fin {
					desde, hasta = i+1, max(i+1, cierre(l, i)-1)
				}
			} else if c != nil {
				if n := strings.Index(l[args[1]:fin], "=>"); n >= 0 {
					desde, hasta = args[1]+n+2, fin-1
				}
			}
		}

		// Lo encadenado: ->skip(), ->only(), ->with()…
		g := phpGrupo{nombre: nombre}
		otros := 0
		final := fin
		for {
			j := len(l) - len(strings.TrimLeft(l[final:], " \t\r\n"))
			c := phpCadena.FindStringSubmatch(l[j:])
			if c == nil {
				break
			}
			final = j + len(c[0])
			abre := -1
			if final < len(l) && l[final] == '(' {
				abre, final = final, cierre(l, final)
			}
			switch c[1] {
			case "skip":
				dentro := ""
				if abre >= 0 {
					dentro = strings.TrimLeft(l[abre+1:], " \t\r\n")
				}
				g.saltada = g.saltada || phpFija.MatchString(dentro)
			case "todo":
				g.saltada = true
			case "only":
				g.sola = true
			case "with":
				if abre < 0 {
					continue
				}
				for _, p := range pyArgumentos(l, abre) {
					if s, ok := cadenaEn(f, p); ok {
						n, hay := conjuntos[s]
						if !hay {
							n = casosSinCuenta
						}
						g.casos = sumaCasos(g.casos, n)
					} else {
						g.casos = sumaCasos(g.casos, phpLista(l, p))
					}
				}
			case "group", "depends":
			default:
				otros++
			}
		}

		if palabra == "describe" {
			if desde >= 0 {
				g.desde, g.hasta = desde, hasta
				grupos = append(grupos, g)
			}
			continue
		}
		b := bloque{nombre: g.nombre, linea: lineaDe(l, m[0]), saltada: g.saltada, sola: g.sola, casos: g.casos}
		var ruta []string
		for _, p := range grupos {
			if p.desde <= m[0] && m[0] < p.hasta {
				ruta = append(ruta, p.nombre)
				b.saltada, b.sola = b.saltada || p.saltada, b.sola || p.sola
				b.casos = sumaCasos(b.casos, p.casos)
			}
		}
		b.nombre = strings.Join(append(ruta, b.nombre), " ")
		if desde >= 0 {
			b.saltada = b.saltada || phpSaltaAlEntrar(l, desde, hasta)
			b.desde, b.hasta = desde, max(desde, final)
		} else {
			// Sin función ni nada que haga algo, queda pendiente.
			b.saltada = b.saltada || otros == 0
			b.desde, b.hasta = fin, final
		}
		out.pruebas = append(out.pruebas, b)
	}
}

// phpLimpia deja en blanco comentarios, cadenas y heredocs sin mover ninguna posición; «#[» se queda.
func phpLimpia(src string) string {
	out := []byte(src)
	blanco := func(a, b int) {
		for i := a; i < min(b, len(out)); i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	hasta := func(i int, fin string) int {
		if n := strings.Index(src[i:], fin); n >= 0 {
			return i + n
		}
		return len(src)
	}
	for i := 0; i < len(src); {
		switch c := src[i]; {
		case strings.HasPrefix(src[i:], "/*"):
			j := hasta(i+2, "*/") + 2
			blanco(i, j)
			i = j
		case strings.HasPrefix(src[i:], "//") || c == '#' && !strings.HasPrefix(src[i:], "#["):
			j := hasta(i, "\n")
			blanco(i, j)
			i = j
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(src) && src[j] != c {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			blanco(i+1, j)
			i = j + 1
		case strings.HasPrefix(src[i:], "<<<"):
			m := phpHeredoc.FindStringSubmatch(src[i:hasta(i, "\n")])
			if m == nil {
				i += 3
				continue
			}
			// Acaba en la línea que empieza por su nombre.
			j := hasta(i, "\n")
			for j < len(src) {
				sig := hasta(j+1, "\n")
				linea := strings.TrimLeft(src[min(j+1, sig):sig], " \t")
				if resto, ok := strings.CutPrefix(linea, m[1]); ok && !phpSigueNombre.MatchString(resto) {
					blanco(i+3, sig-len(resto))
					j = sig - len(resto)
					break
				}
				j = sig
			}
			if j >= len(src) {
				blanco(i+3, len(src))
			}
			i = j
		default:
			i++
		}
	}
	return string(out)
}

var (
	phpHeredoc     = regexp.MustCompile(`^<<<[ \t]*["']?([A-Za-z_]\w*)`)
	phpSigueNombre = regexp.MustCompile(`^\w`)
)
