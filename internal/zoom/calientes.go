package zoom

import (
	"cmp"
	"path"
	"slices"
	"strings"
	"time"
)

const (
	zonasCalientes = 8
	archivosZona   = 5
)

type zona struct {
	veces    int
	archivos map[string]int
}

type zonas map[string]*zona

// apuntar suma a cada parte un cambio, con los archivos suyos que cuentan.
func (z zonas) apuntar(rutas []string) {
	vistas := map[string]bool{}
	for _, r := range rutas {
		p := parteDe(r)
		if p == "" {
			continue
		}
		if z[p] == nil {
			z[p] = &zona{archivos: map[string]int{}}
		}
		if !vistas[p] {
			vistas[p] = true
			z[p].veces++
		}
		z[p].archivos[r]++
	}
}

func (z zonas) lista(total cuentaPartes) []Caliente {
	out := make([]Caliente, 0, len(z))
	for r, v := range z {
		c := Caliente{Ruta: r, Nombre: path.Base(r), Veces: v.veces, Cambios: total[r]}
		for a, n := range v.archivos {
			c.Archivos = append(c.Archivos, ArchivoCaliente{a, n})
		}
		slices.SortFunc(c.Archivos, func(a, b ArchivoCaliente) int {
			return cmp.Or(cmp.Compare(b.Veces, a.Veces), strings.Compare(a.Ruta, b.Ruta))
		})
		c.Archivos = slices.Clone(c.Archivos[:min(archivosZona, len(c.Archivos))])
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Caliente) int {
		return cmp.Or(cmp.Compare(b.Veces, a.Veces), strings.Compare(a.Ruta, b.Ruta))
	})
	return slices.Clip(out[:min(zonasCalientes, len(out))])
}

// calientes cuenta los cruces (otra conversación había tocado ese archivo hace menos de VentanaCruce) y lo deshecho.
func calientes(c []cambio, deshechos map[uint64]bool) Calientes {
	type toque struct {
		quien string
		at    time.Time
	}
	ultimo := map[string]toque{}
	cruces, malos, total := zonas{}, zonas{}, cuentaPartes{}
	for _, x := range c {
		total.sumar(x)
		quien := x.persona + "/" + x.agente
		var cruzados []string
		for _, r := range x.rutas {
			if t, ok := ultimo[r]; ok && t.quien != quien && x.at.Sub(t.at) <= VentanaCruce {
				cruzados = append(cruzados, r)
			}
			ultimo[r] = toque{quien, x.at}
		}
		cruces.apuntar(cruzados)
		if deshechos[x.tx] {
			malos.apuntar(x.rutas)
		}
	}
	return Calientes{Cruces: cruces.lista(total), Deshechos: malos.lista(total)}
}
