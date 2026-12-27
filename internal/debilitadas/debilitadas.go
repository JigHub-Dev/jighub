// Package debilitadas dice si un cambio debilita pruebas, con reglas fijas y sin modelos: pruebas borradas, saltadas, con
// menos comprobaciones o casos, o marcadas para correr solas. Compara las pruebas de los archivos tocados antes y después;
// una prueba movida o renombrada no es una prueba borrada. Es un aviso: no bloquea nada.
package debilitadas

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Rules es la versión de las reglas: lo guardado con otra se vuelve a mirar.
const Rules = 1

// Archivo es un archivo tocado por un cambio.
type Archivo struct {
	Path    string
	OldPath string // solo si cambió de nombre
	Old     []byte // nil si no existía
	New     []byte // nil si ya no existe
}

// Las clases de aviso.
const (
	Borrada = "borrada" // la prueba ya no está
	Saltada = "saltada" // sigue, pero ya no corre
	Menos   = "menos"   // hace menos comprobaciones
	Casos   = "casos"   // prueba menos casos de su tabla
	Sola    = "sola"    // corre sola: las demás de su archivo dejan de correr
)

// Aviso es una prueba debilitada.
type Aviso struct {
	Clase      string `json:"clase"`
	Ruta       string `json:"ruta"` // donde está ahora, o donde estaba si se borró
	Prueba     string `json:"prueba"`
	Linea      int    `json:"linea,omitempty"`       // en el archivo de después; 0 si se borró
	LineaAntes int    `json:"linea_antes,omitempty"` // en el archivo de antes
	Antes      int    `json:"antes,omitempty"`       // comprobaciones o casos
	Despues    int    `json:"despues,omitempty"`
}

// Resultado es lo que se halló en un cambio.
type Resultado struct {
	Avisos []Aviso `json:"avisos"`
	Nuevas int     `json:"nuevas"` // pruebas que el cambio añade, para poner lo quitado en su sitio
}

// prueba es una prueba ya leída.
type prueba struct {
	lang           string
	ruta, nombre   string
	linea          int
	saltada, sola  bool
	bucle          bool
	casos          int
	comprobaciones []comprobacion
	cuerpo         []string // líneas sin espacios sobrantes, sin las vacías ni las que solo cierran
}

type comprobacion struct {
	texto      string
	fontaneria bool // comprobar que un paso no falló: se quita con el paso
}

// Mira dice si hay que leer el contenido de un archivo para mirar sus pruebas.
func Mira(p string) bool { return lenguajeDe(p) != nil }

// Analizar compara las pruebas de los archivos de un cambio antes y después.
func Analizar(archivos []Archivo) Resultado {
	var antes, despues []*prueba
	var ayudasAntes, ayudasDespues []comprobacion
	movido := map[string]string{} // ruta de antes -> ruta de ahora
	borradas := map[string]bool{} // archivos de código que el cambio quita
	for _, a := range archivos {
		old := cmp.Or(a.OldPath, a.Path)
		movido[old] = a.Path
		if a.New == nil && !deArchivoDePruebas(old) {
			borradas[raiz(old)] = true
		}
		if l := lenguajeDe(old); l != nil && a.Old != nil {
			ps, ay := leer(l, old, a.Old)
			antes, ayudasAntes = append(antes, ps...), append(ayudasAntes, ay...)
		}
		if l := lenguajeDe(a.Path); l != nil && a.New != nil {
			ps, ay := leer(l, a.Path, a.New)
			despues, ayudasDespues = append(despues, ps...), append(ayudasDespues, ay...)
		}
	}
	pares, sueltas, nuevas := emparejar(antes, despues, movido)

	// Lo que las pruebas de ahora comprueban y antes no comprobaba nadie en su sitio: ahí va lo que se partió o se sacó a
	// una función.
	ganado := map[string]int{}
	for _, p := range pares {
		for t, n := range sobra(p[1].comprobaciones, p[0].comprobaciones) {
			ganado[t] += n
		}
	}
	for _, p := range nuevas {
		for _, c := range p.comprobaciones {
			ganado[c.texto]++
		}
	}
	for t, n := range sobra(ayudasDespues, ayudasAntes) {
		ganado[t] += n
	}

	res := Resultado{Avisos: []Aviso{}, Nuevas: len(nuevas)}
	for _, p := range sueltas {
		if p.saltada || borradas[raiz(p.ruta)] || fusionada(p, despues) {
			continue
		}
		res.Avisos = append(res.Avisos, Aviso{Clase: Borrada, Ruta: cmp.Or(movido[p.ruta], p.ruta), Prueba: p.nombre, LineaAntes: p.linea})
	}
	for _, par := range pares {
		a, d := par[0], par[1]
		av := Aviso{Ruta: d.ruta, Prueba: d.nombre, Linea: d.linea, LineaAntes: a.linea}
		if d.saltada {
			if !a.saltada {
				av.Clase = Saltada
				res.Avisos = append(res.Avisos, av)
			}
			continue
		}
		if x, y, menos := menosComprobaciones(a, d, ganado); menos {
			av.Clase, av.Antes, av.Despues = Menos, x, y
			res.Avisos = append(res.Avisos, av)
		} else if d.casos >= 0 && d.casos < a.casos && len(d.comprobaciones) <= len(a.comprobaciones) {
			// Con más comprobaciones que antes, las filas se escribieron una a una.
			av.Clase, av.Antes, av.Despues = Casos, a.casos, d.casos
			res.Avisos = append(res.Avisos, av)
		}
		if d.sola && !a.sola {
			av.Clase, av.Antes, av.Despues = Sola, 0, 0
			res.Avisos = append(res.Avisos, av)
		}
	}
	for _, p := range nuevas {
		if p.sola {
			res.Avisos = append(res.Avisos, Aviso{Clase: Sola, Ruta: p.ruta, Prueba: p.nombre, Linea: p.linea})
		}
	}
	slices.SortStableFunc(res.Avisos, func(a, b Aviso) int {
		return cmp.Or(cmp.Compare(a.Ruta, b.Ruta), cmp.Compare(max(a.Linea, a.LineaAntes), max(b.Linea, b.LineaAntes)))
	})
	return res
}

// menosComprobaciones compara las de una prueba antes y después. No cuenta lo que pasó a otra prueba o a una función, ni
// comprobar errores de pasos que se quitaron (salvo que no quede ninguna), ni lo que un bucle nuevo recorre.
func menosComprobaciones(a, d *prueba, ganado map[string]int) (antes, despues int, menos bool) {
	cuenta := func(p *prueba, todas bool) (n int) {
		for _, c := range p.comprobaciones {
			if todas || !c.fontaneria {
				n++
			}
		}
		return n
	}
	todas := cuenta(d, true) == 0
	antes, despues = cuenta(a, todas), cuenta(d, todas)
	if despues >= antes || d.bucle && !a.bucle && despues > 0 {
		return antes, despues, false
	}
	perdidas := antes - despues
	for t, n := range sobra(a.comprobaciones, d.comprobaciones) {
		usadas := min(n, ganado[t], perdidas)
		ganado[t] -= usadas
		perdidas -= usadas
	}
	return antes, despues + (antes - despues - perdidas), perdidas > 0
}

// sobra es cuántas veces está cada comprobación en a de más respecto de b.
func sobra(a, b []comprobacion) map[string]int {
	out := map[string]int{}
	for _, c := range a {
		out[c.texto]++
	}
	for _, c := range b {
		if out[c.texto] > 0 {
			out[c.texto]--
		}
	}
	return out
}

// emparejar busca cada prueba de antes en las de ahora: en su archivo por nombre, en otro por nombre, y renombrada por lo
// que hace.
func emparejar(antes, despues []*prueba, movido map[string]string) (pares [][2]*prueba, sueltas, nuevas []*prueba) {
	usada := make(map[*prueba]bool, len(despues))
	hecha := make(map[*prueba]bool, len(antes))
	porNombre := map[string][]*prueba{}
	for _, d := range despues {
		k := d.lang + "\x00" + d.nombre
		porNombre[k] = append(porNombre[k], d)
	}
	une := func(a, d *prueba) {
		usada[d], hecha[a] = true, true
		pares = append(pares, [2]*prueba{a, d})
	}
	for _, mismoArchivo := range []bool{true, false} {
		for _, a := range antes {
			if hecha[a] {
				continue
			}
			var mejor *prueba
			nota := -1.0
			for _, d := range porNombre[a.lang+"\x00"+a.nombre] {
				if usada[d] || mismoArchivo && d.ruta != movido[a.ruta] {
					continue
				}
				if s := parecido(a.cuerpo, d.cuerpo); s > nota {
					mejor, nota = d, s
				}
			}
			if mejor != nil {
				une(a, mejor)
			}
		}
	}
	// Renombradas: las más parecidas primero.
	type candidata struct {
		a, d *prueba
		s    float64
	}
	var cs []candidata
	var libresA, libresD []*prueba
	for _, a := range antes {
		if !hecha[a] {
			libresA = append(libresA, a)
		}
	}
	for _, d := range despues {
		if !usada[d] {
			libresD = append(libresD, d)
		}
	}
	if len(libresA)*len(libresD) <= maxCruces {
		for _, a := range libresA {
			for _, d := range libresD {
				if a.lang == d.lang {
					s := parecido(a.cuerpo, d.cuerpo)
					// Con un nombre casi igual en su mismo archivo basta menos en común: se renombró y se retocó.
					n := 0.0
					if d.ruta == movido[a.ruta] {
						n = parecido(palabras(a.nombre), palabras(d.nombre))
					}
					if s >= renombrada || n >= mismoNombre && s >= retocada {
						cs = append(cs, candidata{a, d, s + n})
					}
				}
			}
		}
	}
	slices.SortStableFunc(cs, func(x, y candidata) int { return cmp.Compare(y.s, x.s) })
	for _, c := range cs {
		if !hecha[c.a] && !usada[c.d] {
			une(c.a, c.d)
		}
	}
	for _, a := range antes {
		if !hecha[a] {
			sueltas = append(sueltas, a)
		}
	}
	for _, d := range despues {
		if !usada[d] {
			nuevas = append(nuevas, d)
		}
	}
	return pares, sueltas, nuevas
}

const (
	renombrada  = 0.6   // parte de líneas en común para tomarla por la misma con otro nombre
	mismoNombre = 0.75  // parte de palabras en común para dar dos nombres por casi iguales
	retocada    = 0.25  // y entonces, la parte de líneas que basta
	contenida   = 0.8   // parte de sus líneas dentro de otra para tomarla por unida a ella
	maxCruces   = 40000 // con más candidatas no se buscan renombres por parecido
)

func comunes(a, b []string) (n int) {
	m := make(map[string]int, len(b))
	for _, l := range b {
		m[l]++
	}
	for _, l := range a {
		if m[l] > 0 {
			m[l]--
			n++
		}
	}
	return n
}

// parecido va de 0 a 1.
func parecido(a, b []string) float64 {
	if len(a)+len(b) == 0 {
		return 1
	}
	return 2 * float64(comunes(a, b)) / float64(len(a)+len(b))
}

// palabras parte un nombre de prueba: «TestAvisaUnaVez» y «avisa una vez» dan las mismas.
func palabras(nombre string) (out []string) {
	for _, m := range palabra.FindAllString(nombre, -1) {
		out = append(out, strings.ToLower(m))
	}
	return out
}

var palabra = regexp.MustCompile(`\p{Lu}+\p{Ll}*|\p{Ll}+|\d+`)

// fusionada dice si lo que hacía p está ahora dentro de otra prueba. Una prueba de una o dos líneas no alcanza para decirlo.
func fusionada(p *prueba, despues []*prueba) bool {
	if len(p.cuerpo) < 3 {
		return false
	}
	return slices.ContainsFunc(despues, func(d *prueba) bool {
		return d.lang == p.lang && !d.saltada && float64(comunes(p.cuerpo, d.cuerpo)) >= contenida*float64(len(p.cuerpo))
	})
}

// Sin separador solo cuenta con mayúscula: «FooTest» es de pruebas y «latest» no.
var sufijoPrueba = regexp.MustCompile(`((?i:[._-](test|tests|spec|specs))|Tests?|Spec|IT)$`)

// raiz es el nombre de un archivo sin carpeta, extensión ni la marca de prueba: el de «x_test.go» y el de «x.go» son «x».
func raiz(p string) string {
	b := path.Base(p)
	ext := path.Ext(b)
	b = strings.TrimSuffix(b, ext)
	if extJS.MatchString(ext) { // «Foo.test.ts» prueba a «Foo.tsx»
		ext = ".js"
	}
	b = strings.TrimPrefix(b, "test_")
	return strings.ToLower(sufijoPrueba.ReplaceAllString(b, "")) + ext
}

// deArchivoDePruebas dice si un archivo es de pruebas por su nombre o su carpeta: quitarlo no es quitar código.
func deArchivoDePruebas(p string) bool {
	b := path.Base(p)
	sin := strings.TrimSuffix(b, path.Ext(b))
	return sufijoPrueba.MatchString(sin) || strings.HasPrefix(sin, "test_") || carpetaPrueba.MatchString(p)
}

var extJS = regexp.MustCompile(`^\.[cm]?[jt]sx?$`)

var carpetaPrueba = regexp.MustCompile(`(^|/)(tests?|__tests__|specs?|e2e)/`)
