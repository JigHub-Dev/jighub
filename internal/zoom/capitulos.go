package zoom

// Cómo se parte la historia. Todo corte se decide mirando solo lo anterior (o, al partir un capítulo grande, lo que cabe en
// él): los capítulos cerrados no cambian al entrar cambios, y por eso su primer @N sirve de identificador.

import (
	"cmp"
	"maps"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// maxCambios es lo más que mide un capítulo: al llegar se parte por donde más cambia la parte del código que se toca.
	maxCambios = 450
	// minTema es lo menos que queda antes de ese corte, y ventanaTema, lo que se compara a cada lado.
	minTema     = 150
	ventanaTema = 80
	// pausa es el silencio que cierra un capítulo, si ya tiene minPausa cambios.
	pausa    = 3 * time.Hour
	minPausa = 40
	// minVersion son los cambios que necesita un capítulo para que una versión publicada lo cierre.
	minVersion = 20
	// semana es lo más que dura un capítulo.
	semana = 7 * 24 * time.Hour
)

type tramo struct {
	desde, hasta int // índices, hasta sin incluir
	cierre       Cierre
}

// cortar parte la historia. Los límites de los capítulos cerrados que tienen título guardado (fijos, por primer @N) se
// respetan: las reglas parten solo lo que queda entre ellos.
func cortar(c []cambio, vs []version, fijos []limites) []tramo {
	var out []tramo
	ini := 0
	porTx := func(x cambio, tx uint64) int { return cmp.Compare(x.tx, tx) }
	libre := func(hasta int) {
		for _, t := range cortarLibre(c[ini:hasta], vs) {
			t.desde, t.hasta = t.desde+ini, t.hasta+ini
			if t.cierre == CierreAbierto && t.hasta < len(c) {
				t.cierre = CierreTema
			}
			out = append(out, t)
		}
	}
	for _, f := range fijos {
		a, hay := slices.BinarySearchFunc(c, f.desde, porTx)
		b, fin := slices.BinarySearchFunc(c, f.hasta, porTx)
		if !hay || !fin || a < ini || b < a {
			continue
		}
		libre(a)
		out = append(out, tramo{a, b + 1, CierreTema})
		ini = b + 1
	}
	libre(len(c))
	return out
}

// cortarLibre parte un tramo solo con las reglas.
func cortarLibre(c []cambio, vs []version) []tramo {
	var out []tramo
	ini, v := 0, 0
	corta := func(fin int, por Cierre) {
		out = append(out, tramo{ini, fin, por})
		ini = fin
	}
	for i := range c {
		if i > ini {
			switch {
			case c[i].at.Sub(c[i-1].at) >= pausa && i-ini >= minPausa:
				corta(i, CierrePausa)
			case c[i].at.Sub(c[ini].at) > semana:
				corta(i, CierreTiempo)
			case i-ini >= maxCambios:
				corta(mejorCorte(c, ini), CierreTema)
			}
		}
		// ¿Hay una versión publicada entre este cambio y el siguiente?
		hay := false
		for ; v < len(vs) && (i+1 == len(c) || vs[v].tx < c[i+1].tx); v++ {
			hay = hay || vs[v].tx >= c[i].tx
		}
		if hay && i+1-ini >= minVersion {
			corta(i+1, CierreVersion)
		}
	}
	if ini < len(c) {
		corta(len(c), CierreAbierto)
	}
	return out
}

// mejorCorte busca dónde partir el capítulo que empieza en ini y ya mide maxCambios.
func mejorCorte(c []cambio, ini int) int {
	mejor, nota := ini+minTema, -1.0
	for k := ini + minTema; k <= ini+maxCambios-ventanaTema; k++ {
		n := 1 - parecido(reparto(c[k-ventanaTema:k]), reparto(c[k:k+ventanaTema])) +
			min(c[k].at.Sub(c[k-1].at).Hours(), 1)
		if n > nota {
			mejor, nota = k, n
		}
	}
	return mejor
}

// reparto es cuánto del trabajo de un tramo cayó en cada parte; cada cambio pesa uno.
func reparto(c []cambio) map[string]float64 {
	out := map[string]float64{}
	for _, x := range c {
		for _, p := range x.partes {
			out[p] += 1 / float64(len(x.partes))
		}
	}
	return out
}

func parecido(a, b map[string]float64) float64 {
	var ab, aa, bb float64
	for k, v := range a {
		ab += v * b[k]
		aa += v * v
	}
	for _, v := range b {
		bb += v * v
	}
	if aa == 0 || bb == 0 {
		return 1
	}
	return ab / math.Sqrt(aa*bb)
}

// contenedoras son las carpetas que no dicen de qué parte es algo: la parte es la que va dentro.
var contenedoras = map[string]bool{"internal": true, "pkg": true, "src": true, "cmd": true, "lib": true, "libs": true,
	"apps": true, "packages": true, "crates": true, "services": true, "modules": true}

// parteDe es la parte del código de una ruta; "" si el archivo está suelto en la raíz.
func parteDe(ruta string) string {
	i := strings.IndexByte(ruta, '/')
	if i < 0 {
		return ""
	}
	if !contenedoras[ruta[:i]] {
		return ruta[:i]
	}
	if j := strings.IndexByte(ruta[i+1:], '/'); j >= 0 {
		return ruta[:i+1+j]
	}
	return ruta[:i]
}

// partesDe son las partes que toca un cambio, cada una una vez.
func partesDe(rutas []string) []string {
	var out []string
	for _, r := range rutas {
		if p := parteDe(r); p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// cuentaPartes es en cuántos cambios se tocó cada parte.
type cuentaPartes map[string]int

func (n cuentaPartes) sumar(c cambio) {
	for _, p := range c.partes {
		n[p]++
	}
}

// principales son las k partes de mayor nota.
func principales(n cuentaPartes, nota func(ruta string, veces int) float64, k int) []Parte {
	out := make([]Parte, 0, len(n))
	for r, v := range n {
		out = append(out, Parte{Ruta: r, Nombre: path.Base(r), Cambios: v})
	}
	slices.SortFunc(out, func(a, b Parte) int {
		x, y := nota(a.Ruta, a.Cambios), nota(b.Ruta, b.Cambios)
		switch {
		case x > y:
			return -1
		case x < y:
			return 1
		}
		return strings.Compare(a.Ruta, b.Ruta)
	})
	return slices.Clip(out[:min(k, len(out))])
}

// agrupar arma la historia: c va del más antiguo al más nuevo y vs, por @N. titulos son los guardados, por primer @N.
func agrupar(slug string, c []cambio, vs []version, pedidos map[uint64]pedido, deshechos map[uint64]bool, titulos []guardado) *Historia {
	h := &Historia{Cambios: len(c), Calientes: calientes(c, deshechos)}
	// Lo que distingue a un capítulo se mide contra la historia hasta su final, no contra la de después: su nombre no cambia.
	total, hastaAqui := cuentaPartes{}, 0
	v := 0
	validos, fijos := casan(c, titulos)
	for _, t := range cortar(c, vs, fijos) {
		parte := c[t.desde:t.hasta]
		cap := Capitulo{
			ID:    "c" + strconv.FormatUint(parte[0].tx, 10),
			Desde: parte[0].tx, Hasta: parte[len(parte)-1].tx,
			Inicio: parte[0].at, Fin: parte[len(parte)-1].at,
			Cierre: t.cierre, Cambios: len(parte),
		}
		fin := uint64(math.MaxUint64) // hasta dónde alcanzan sus versiones: lo anterior al primer cambio del siguiente
		if t.hasta < len(c) {
			fin = c[t.hasta].tx
		}
		for ; v < len(vs) && vs[v].tx < fin; v++ {
			if vs[v].tx >= cap.Desde {
				cap.Version, cap.VersionTitulo = vs[v].tag, vs[v].titulo
			}
		}

		propias := cuentaPartes{}
		personas, agentes := map[string]int{}, map[string]int{}
		for _, x := range parte {
			propias.sumar(x)
			total.sumar(x)
			if x.persona != "" {
				personas[x.persona]++
			}
			agentes[x.agente]++
			if deshechos[x.tx] {
				cap.Deshechos++
			}
		}
		hastaAqui += len(parte)
		// Pesa lo que se movió y que se moviera aquí más que de costumbre; lo que apenas se tocó no cuenta.
		movidas := maps.Clone(propias)
		maps.DeleteFunc(movidas, func(_ string, n int) bool { return n < 2 && len(parte) > 4 || n*20 < len(parte) })
		cap.Partes = principales(movidas, func(r string, n int) float64 {
			aqui := float64(n) / float64(len(parte))
			siempre := float64(total[r]) / float64(hastaAqui)
			return float64(n) * math.Sqrt(aqui/siempre)
		}, 4)
		cap.Personas = quienes(personas, 0)
		cap.Agentes, cap.NAgentes = quienes(agentes, 6), len(agentes)
		agruparCapitulo(&cap, parte, pedidos, deshechos)
		cap.Frase = fraseDe(slug, &cap, parte)
		cap.Temas = temasDe(parte)
		if g, ok := validos[cap.Desde]; ok {
			g.aplicar(&cap, parte)
		} else {
			cap.Pendiente = cap.Cierre != CierreAbierto
		}
		h.Capitulos = append(h.Capitulos, cap)
	}
	slices.Reverse(h.Capitulos)
	return h
}

// quienes ordena de más a menos cambios y deja k (0: todos).
func quienes(n map[string]int, k int) []Quien {
	out := make([]Quien, 0, len(n))
	for nombre, v := range n {
		out = append(out, Quien{nombre, v})
	}
	slices.SortFunc(out, func(a, b Quien) int {
		if a.Cambios != b.Cambios {
			return b.Cambios - a.Cambios
		}
		return strings.Compare(a.Nombre, b.Nombre)
	})
	if k > 0 && len(out) > k {
		out = slices.Clip(out[:k])
	}
	return out
}
