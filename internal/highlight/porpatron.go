package highlight

import (
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// lexers.Match prueba los cientos de patrones de chroma con cada nombre (~2 ms): filtrar por lenguaje los 90 000 archivos de un
// árbol grande pasaba del plazo. Aquí se ordenan una sola vez: nombres exactos, colas («*.ext», también las de «*.[1-9]») y
// comienzos («bash_*»), cada uno con su ganador ya elegido. La tabla sale de chroma: no guarda nada de los nombres preguntados.

// sufijosIgnorados son los que chroma quita a un nombre antes de compararlo (copias de editor y de paquetes).
var sufijosIgnorados = []string{
	"~", ".bak", ".old", ".orig", ".dpkg-dist", ".dpkg-old", ".ucf-dist", ".ucf-new", ".ucf-old", ".rpmnew", ".rpmorig", ".rpmsave", ".in",
}

// eleccion es un lenguaje y su nombre en minúsculas.
type eleccion struct {
	lexer  chroma.Lexer
	nombre string
}

// grupo son los patrones que se encuentran con una misma clave, separados en las dos listas de chroma: 0 es Filenames y 1,
// AliasFilenames. Cada patrón tiene un número según su sitio en el registro.
type grupo struct {
	numeros [2][]int
	solo    [2]*eleccion // quién gana si no coincide ningún otro grupo
}

type conClave struct {
	clave string
	g     *grupo
}

type tabla struct {
	numerados       []chroma.Lexer
	elecciones      map[chroma.Lexer]*eleccion
	exactos, colas  map[string]*grupo
	prefijos, otros []conClave // «texto*», y lo que solo sabe comparar filepath.Match (hoy nada); se recorren enteros
	maxCola         int
	// Descartes por un byte, para que el caso corriente no consulte lo que no puede coincidir.
	finales   [256]bool   // último byte de algún sufijo ignorado
	finCola   [256]bool   // último byte de alguna cola
	largos    [256]uint64 // por primer byte, los largos (hasta 63) de los nombres exactos
	comienzan [256]bool   // primer byte de algún comienzo
}

func largo(s string) uint64 { return 1 << min(len(s), 63) }

const comodines = `*?[\`

// colasDe convierte «*.ext», con clases como [1-9] o [bp], en las terminaciones que acepta.
func colasDe(patron string) ([]string, bool) {
	resto, ok := strings.CutPrefix(patron, "*")
	if !ok || !strings.HasPrefix(resto, ".") {
		return nil, false
	}
	colas := []string{""}
	for resto != "" {
		letras := resto[:1]
		switch {
		case resto[0] == '[':
			clase, sigue, cerrada := strings.Cut(resto[1:], "]")
			if !cerrada || clase == "" || strings.ContainsAny(clase, `^\`) || strings.IndexFunc(clase, func(r rune) bool { return r > 0x7f }) >= 0 {
				return nil, false
			}
			letras, resto = "", sigue
			for i := 0; i < len(clase); i++ {
				if i+2 < len(clase) && clase[i+1] == '-' {
					for c := clase[i]; c <= clase[i+2]; c++ {
						letras += string(rune(c))
					}
					i += 2
				} else {
					letras += clase[i : i+1]
				}
			}
		case strings.ContainsAny(letras, comodines):
			return nil, false
		default:
			resto = resto[1:]
			for i := range colas {
				colas[i] += letras
			}
			continue
		}
		var abiertas []string
		for _, c := range colas {
			for i := 0; i < len(letras); i++ {
				abiertas = append(abiertas, c+letras[i:i+1])
			}
		}
		colas = abiertas
	}
	return colas, true
}

func (t *tabla) poner(sueltos map[bool]map[string]*grupo, lista int, patron string, l chroma.Lexer) {
	n := len(t.numerados)
	t.numerados = append(t.numerados, l)
	en := func(m map[string]*grupo, clave string) {
		g := m[clave]
		if g == nil {
			g = &grupo{}
			m[clave] = g
		}
		g.numeros[lista] = append(g.numeros[lista], n)
	}
	if !strings.ContainsAny(patron, comodines) {
		en(t.exactos, patron)
		t.largos[patron[0]] |= largo(patron)
	} else if colas, ok := colasDe(patron); ok {
		for _, c := range colas {
			en(t.colas, c)
			t.finCola[c[len(c)-1]] = true
			t.maxCola = max(t.maxCola, len(c))
		}
	} else if p, ok := strings.CutSuffix(patron, "*"); ok && !strings.ContainsAny(p, comodines) {
		en(sueltos[true], p)
	} else {
		en(sueltos[false], patron)
	}
}

// ganador elige entre los patrones que coinciden. El desempate entre lenguajes de la misma prioridad es el de sort.Sort, que no
// es estable: se le da la misma lista que arma chroma, en el orden del registro y con cada patrón una vez.
func (t *tabla) ganador(numeros []int) *eleccion {
	slices.Sort(numeros)
	numeros = slices.Compact(numeros)
	elegidos := make(chroma.PrioritisedLexers, len(numeros))
	for i, n := range numeros {
		elegidos[i] = t.numerados[n]
	}
	sort.Sort(elegidos)
	return t.elecciones[elegidos[0]]
}

var laTabla = sync.OnceValue(func() *tabla {
	t := &tabla{
		elecciones: map[chroma.Lexer]*eleccion{},
		exactos:    map[string]*grupo{}, colas: map[string]*grupo{},
	}
	sueltos := map[bool]map[string]*grupo{true: {}, false: {}} // true: comienzos
	for _, suf := range sufijosIgnorados {
		t.finales[suf[len(suf)-1]] = true
	}
	for _, l := range lexers.GlobalLexerRegistry.Lexers {
		c := l.Config()
		t.elecciones[l] = &eleccion{l, strings.ToLower(c.Name)}
		for _, p := range c.Filenames {
			t.poner(sueltos, 0, p, l)
		}
		for _, p := range c.AliasFilenames {
			t.poner(sueltos, 1, p, l)
		}
	}
	for clave, g := range sueltos[true] {
		t.prefijos = append(t.prefijos, conClave{clave, g})
		t.comienzan[clave[0]] = true
	}
	for clave, g := range sueltos[false] {
		t.otros = append(t.otros, conClave{clave, g})
	}
	for _, m := range []map[string]*grupo{t.exactos, t.colas, sueltos[true], sueltos[false]} {
		for _, g := range m {
			for i, numeros := range g.numeros {
				if len(numeros) > 0 {
					g.solo[i] = t.ganador(slices.Clone(numeros))
				}
			}
		}
	}
	return t
})

// mirar suma a hallados los grupos con algún patrón que acepta el nombre c.
func (t *tabla) mirar(c string, hallados []*grupo) []*grupo {
	if c != "" {
		primero := c[0]
		if t.largos[primero]&largo(c) != 0 {
			if g := t.exactos[c]; g != nil {
				hallados = append(hallados, g)
			}
		}
		// Solo las colas que caben en la tabla: un nombre larguísimo lleno de puntos no cuesta más.
		if t.finCola[c[len(c)-1]] {
			for i := max(0, len(c)-t.maxCola); i < len(c); i++ {
				if c[i] == '.' {
					if g := t.colas[c[i:]]; g != nil {
						hallados = append(hallados, g)
					}
				}
			}
		}
		if t.comienzan[primero] {
			for _, p := range t.prefijos {
				if strings.HasPrefix(c, p.clave) {
					hallados = append(hallados, p.g)
				}
			}
		}
	}
	for _, p := range t.otros {
		if ok, _ := filepath.Match(p.clave, c); ok {
			hallados = append(hallados, p.g)
		}
	}
	return hallados
}

// elegir es lexers.Match: se miran el nombre y el nombre sin el sufijo ignorado que tenga, y gana Filenames sobre AliasFilenames.
func elegir(name string) *eleccion {
	t := laTabla()
	base := filepath.Base(name)
	var sitio [6]*grupo
	hallados := t.mirar(base, sitio[:0])
	if t.finales[base[len(base)-1]] { // Base nunca devuelve vacío
		for _, suf := range sufijosIgnorados {
			if sin, ok := strings.CutSuffix(base, suf); ok {
				hallados = t.mirar(sin, hallados)
			}
		}
	}
	for lista := range 2 {
		var uno *grupo
		varios := false
		for _, g := range hallados {
			if len(g.numeros[lista]) > 0 {
				varios = varios || uno != nil && uno != g
				uno = g
			}
		}
		if varios {
			var numeros []int
			for _, g := range hallados {
				numeros = append(numeros, g.numeros[lista]...)
			}
			return t.ganador(numeros)
		}
		if uno != nil {
			return uno.solo[lista]
		}
	}
	return nil
}

// Match da lo mismo que lexers.Match, en menos de un microsegundo también la primera vez que ve un nombre.
func Match(name string) chroma.Lexer {
	if e := elegir(name); e != nil {
		return e.lexer
	}
	return nil
}

// MatchName es el nombre, en minúsculas, del lenguaje que da Match ("" si no hay), sin reservar memoria.
func MatchName(name string) string {
	if e := elegir(name); e != nil {
		return e.nombre
	}
	return ""
}

// porPatron es Match con lo que chroma no conoce por su extensión.
func porPatron(name string) chroma.Lexer {
	base := path.Base(name)
	for _, ext := range []string{".geojson", ".topojson"} {
		if stem, ok := strings.CutSuffix(base, ext); ok {
			base = stem + ".json"
		}
	}
	return Match(base)
}
