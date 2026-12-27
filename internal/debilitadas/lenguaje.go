package debilitadas

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// Cada lenguaje se apunta en su archivo (registrar, en init). Lee el texto «limpio»: el original con los comentarios y lo de
// dentro de las cadenas en blanco, del mismo largo, para que una llave o la palabra «skip» dentro de ellos no cuenten.

type lenguaje struct {
	nombre string
	// es dice si un archivo de esa ruta puede traer pruebas.
	es       func(ruta string) bool
	sintaxis sintaxis
	// limpia sustituye a la limpieza por sintaxis en quien necesita más; puede ser nil.
	limpia func(src string) string
	// leer halla las pruebas y las funciones de ayuda de un archivo.
	leer func(f fuente) lectura
	// comprueba casa cada comprobación en una línea limpia.
	comprueba *regexp.Regexp
	// fontaneria casa las comprobaciones que solo miran si un paso falló; puede ser nil.
	fontaneria *regexp.Regexp
	// llamada casa lo que llama a una ayuda, con su nombre en el primer grupo; nil es «nombre(».
	llamada *regexp.Regexp
	// bucle casa lo que repite dentro del cuerpo de una prueba.
	bucle *regexp.Regexp
}

// fuente es un archivo: orig y limpio miden lo mismo y sus posiciones coinciden.
type fuente struct{ ruta, orig, limpio string }

// bloque es una prueba o una función de ayuda. desde y hasta son posiciones de su cuerpo, sin la línea que la declara.
type bloque struct {
	nombre        string // el que la distingue en su archivo, con los grupos que la envuelven
	desde, hasta  int
	linea         int // desde 1, la de su declaración
	saltada, sola bool
	casos         int // filas de su tabla de casos; 0 si no tiene, -1 si no se pueden contar
}

// casosSinCuenta son los de una prueba que saca sus filas de otro sitio (un proveedor, otra constante): no se pueden contar, y
// por eso no se dice que sean menos.
const casosSinCuenta = -1

// sumaCasos suma dos tablas; si una no se ve, tampoco el total.
func sumaCasos(a, b int) int {
	if a < 0 || b < 0 {
		return casosSinCuenta
	}
	return a + b
}

type lectura struct{ pruebas, ayudas []bloque }

var lenguajes []*lenguaje

func registrar(l *lenguaje) { lenguajes = append(lenguajes, l) }

// maxArchivo es el archivo más grande que se lee.
const maxArchivo = 1 << 20

var fueraSiempre = regexp.MustCompile(`(^|/)(node_modules|vendor|third_party|testdata|fixtures|__snapshots__|dist|target)/`)

func lenguajeDe(ruta string) *lenguaje {
	if fueraSiempre.MatchString(ruta) {
		return nil
	}
	i := slices.IndexFunc(lenguajes, func(l *lenguaje) bool { return l.es(ruta) })
	if i < 0 {
		return nil
	}
	return lenguajes[i]
}

// leer devuelve las pruebas de un archivo y las comprobaciones de sus funciones de ayuda.
func leer(l *lenguaje, ruta string, data []byte) ([]*prueba, []comprobacion) {
	if len(data) > maxArchivo {
		return nil, nil
	}
	f := fuente{ruta: ruta, orig: string(data)}
	if l.limpia != nil {
		f.limpio = l.limpia(f.orig)
	} else {
		f.limpio = limpiar(f.orig, l.sintaxis)
	}
	got := l.leer(f)
	ayudas := map[string][]comprobacion{}
	var sueltas []comprobacion
	for _, b := range got.ayudas {
		c := comprobaciones(l, f, b)
		ayudas[b.nombre] = append(ayudas[b.nombre], c...)
		sueltas = append(sueltas, c...)
	}
	out := make([]*prueba, 0, len(got.pruebas))
	for _, b := range got.pruebas {
		p := &prueba{lang: l.nombre, ruta: ruta, nombre: b.nombre, linea: b.linea, saltada: b.saltada, sola: b.sola, casos: b.casos,
			comprobaciones: comprobaciones(l, f, b)}
		limpio := f.limpio[b.desde:b.hasta]
		p.bucle = l.bucle != nil && l.bucle.MatchString(limpio)
		for _, m := range cmp.Or(l.llamada, llamada).FindAllStringSubmatch(limpio, -1) {
			// Lo que la ayuda comprueba cuenta en quien la llama, salvo que su nombre ya cuente como comprobación.
			if c := ayudas[m[1]]; c != nil && !l.comprueba.MatchString(m[0]) {
				p.comprobaciones = append(p.comprobaciones, c...)
			}
		}
		for line := range strings.SplitSeq(f.orig[b.desde:b.hasta], "\n") {
			if line = normal(line); strings.Trim(line, "{}()[];, ") != "" && line != "end" {
				p.cuerpo = append(p.cuerpo, line)
			}
		}
		out = append(out, p)
	}
	return out, sueltas
}

var llamada = regexp.MustCompile(`\b([A-Za-z_]\w*)[?!]?\s*\(`)

func normal(line string) string { return strings.Join(strings.Fields(line), " ") }

func comprobaciones(l *lenguaje, f fuente, b bloque) []comprobacion {
	var out []comprobacion
	for at := b.desde; at < b.hasta; {
		end := at + strings.IndexByte(f.limpio[at:b.hasta], '\n')
		if end < at {
			end = b.hasta
		}
		limpio := f.limpio[at:end]
		if n := len(l.comprueba.FindAllStringIndex(limpio, -1)); n > 0 {
			c := comprobacion{texto: normal(f.orig[at:end]), fontaneria: l.fontaneria != nil && l.fontaneria.MatchString(limpio)}
			for range n {
				out = append(out, c)
			}
		}
		at = end + 1
	}
	return out
}

// lineaDe es la línea, desde 1, de la posición i.
func lineaDe(s string, i int) int { return strings.Count(s[:i], "\n") + 1 }

// cierre devuelve la posición siguiente al paréntesis, corchete o llave que cierra el que hay en limpio[i]; el largo del
// texto si no cierra.
func cierre(limpio string, i int) int {
	depth := 0
	for ; i < len(limpio); i++ {
		switch limpio[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth--; depth <= 0 {
				return i + 1
			}
		}
	}
	return len(limpio)
}

var condicion = regexp.MustCompile(`\b(if|else|elif|switch|when|match|case|select|for|foreach|while|unless|guard|catch|rescue|except)\b`)

// condicional dice si la posición pos está, entre desde y ella, dentro de un bloque que depende de algo: saltar una prueba
// solo en un sistema no es debilitarla. También lo es «salta() if algo» en la misma línea.
func condicional(limpio string, desde, pos int) bool {
	var abiertas []bool
	cabecera := desde
	for i := desde; i < pos; i++ {
		switch limpio[i] {
		case '{':
			abiertas = append(abiertas, condicion.MatchString(limpio[cabecera:i]))
			cabecera = i + 1
		case '}':
			if len(abiertas) > 0 {
				abiertas = abiertas[:len(abiertas)-1]
			}
			cabecera = i + 1
		case ';', '\n':
			cabecera = i + 1
		}
	}
	end := pos + strings.IndexByte(limpio[pos:], '\n')
	if end < pos {
		end = len(limpio)
	}
	return slices.Contains(abiertas, true) || condicion.MatchString(limpio[cabecera:end])
}

// elementos cuenta los de primer nivel separados por comas dentro del paréntesis, corchete o llave que abre en limpio[i].
func elementos(limpio string, i int) (n int) {
	end := cierre(limpio, i)
	depth, algo := 0, false
	for j := i + 1; j < end-1; j++ {
		switch limpio[j] {
		case '(', '[', '{':
			depth++
			algo = true
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				if algo {
					n++
				}
				algo = false
			}
		case ' ', '\n', '\t', '\r':
		default:
			algo = true
		}
	}
	if algo {
		n++
	}
	return n
}

// cadenaEn devuelve lo que dice la cadena cuya comilla de apertura está en la posición i.
func cadenaEn(f fuente, i int) (string, bool) {
	if i >= len(f.limpio) {
		return "", false
	}
	q := f.limpio[i]
	if q != '"' && q != '\'' && q != '`' {
		return "", false
	}
	j := strings.IndexByte(f.limpio[i+1:], q)
	if j < 0 {
		return "", false
	}
	return normal(f.orig[i+1 : i+1+j]), true
}
