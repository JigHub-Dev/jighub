package vcodigo

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/zoom"
)

// ZoomGruposALaVista son los pedidos o encargos que un capítulo enseña antes de pedir el resto.
const ZoomGruposALaVista = 40

// zoomCalientesALaVista son las partes que se nombran en cada lista de zonas calientes y se marcan en los capítulos.
const zoomCalientesALaVista = 5

// ZoomVM es uno de los niveles de la historia con zoom: el mapa de capítulos, un capítulo o un grupo de cambios.
type ZoomVM struct {
	Base     string
	Nivel    int // 1 capítulos, 2 un capítulo, 3 sus cambios
	Caliente bool
	Todos    bool   // en un capítulo, todos los grupos
	Atrasado uint64 // hasta qué @N llega lo agrupado, si va por detrás de la punta

	H                   *zoom.Historia
	Cap                 zoom.Capitulo
	Anterior, Siguiente string // ids de los capítulos vecinos (el anterior en el tiempo y el siguiente)
	Grupo               zoom.Grupo
	Sueltos             bool // el nivel 3 es el de los cambios sueltos

	Pagina, Paginas int // del nivel 3
}

// Href es la dirección de un nivel: sin capítulo, el mapa; con capítulo y sin grupo, el capítulo.
func (z ZoomVM) Href(cap, grupo string) string { return z.href(cap, grupo, z.Caliente, nil) }

func (z ZoomVM) href(cap, grupo string, hot bool, extra url.Values) string {
	q := url.Values{}
	for k, v := range extra {
		q[k] = v
	}
	if cap != "" {
		q.Set("capitulo", cap)
	}
	if grupo != "" {
		q.Set("grupo", grupo)
	}
	if hot {
		q.Set("calientes", "1")
	}
	if cap == "" && grupo == "" {
		q.Set("vista", "capitulos")
	}
	return z.Base + "/historia?" + q.Encode()
}

// Alterna es la misma vista con la capa de zonas calientes puesta o quitada.
func (z ZoomVM) Alterna() string { return z.href("", "", !z.Caliente, nil) }

func (z ZoomVM) todosHref() string {
	return z.href(z.Cap.ID, "", z.Caliente, url.Values{"todos": {"1"}})
}

func (z ZoomVM) paginaHref(p int) string {
	return z.href(z.Cap.ID, z.GrupoID(), z.Caliente, url.Values{"p": {strconv.Itoa(p)}})
}

// GrupoID es el id del grupo que se mira.
func (z ZoomVM) GrupoID() string {
	if z.Sueltos {
		return "sueltos"
	}
	return z.Grupo.ID
}

func (z ZoomVM) comparaHref() string {
	de := z.Cap.Desde
	if de > 1 {
		de--
	}
	return z.Base + "/comparar/@" + strconv.FormatUint(de, 10) + "..@" + strconv.FormatUint(z.Cap.Hasta, 10)
}

// mayor es el capítulo con más cambios: la medida de las barras.
func (z ZoomVM) mayor() int {
	m := 1
	for _, c := range z.H.Capitulos {
		m = max(m, c.Cambios)
	}
	return m
}

// ancho es el de una barra de n sobre total, en centésimas y nunca invisible si hay algo.
func ancho(n, total int) string {
	if n <= 0 || total <= 0 {
		return "0"
	}
	return strconv.FormatFloat(max(1.5, float64(n)*100/float64(total)), 'f', 1, 64)
}

func primeras[T any](s []T, n int) []T { return s[:min(len(s), n)] }

// conversaciones son las tres de un capítulo que se nombran, sin las que se llaman como una persona ya nombrada, y cuántas más hay.
func conversaciones(c zoom.Capitulo) (vistas []zoom.Quien, mas int) {
	persona := map[string]bool{}
	for _, q := range c.Personas {
		persona[q.Nombre] = true
	}
	mas = c.NAgentes
	for _, q := range c.Agentes {
		switch {
		case persona[q.Nombre]:
			mas--
		case len(vistas) < 3:
			vistas = append(vistas, q)
			mas--
		}
	}
	return vistas, max(mas, 0)
}

// parteNombre es el nombre corto de una parte, o su ruta si otra de la misma lista se llama igual («internal/web» y «web»).
func parteNombre(all []zoom.Parte, p zoom.Parte) string {
	for _, o := range all {
		if o.Nombre == p.Nombre && o.Ruta != p.Ruta {
			return p.Ruta
		}
	}
	return p.Nombre
}

// enCalientes dice si una parte está entre las calientes de la lista.
func enCalientes(list []zoom.Caliente, ruta string) bool {
	for _, c := range primeras(list, zoomCalientesALaVista) {
		if c.Ruta == ruta {
			return true
		}
	}
	return false
}

func (z ZoomVM) chocan(ruta string) bool {
	return z.Caliente && enCalientes(z.H.Calientes.Cruces, ruta)
}
func (z ZoomVM) deshacen(ruta string) bool {
	return z.Caliente && enCalientes(z.H.Calientes.Deshechos, ruta)
}

// ZoomNombre es el nombre de un capítulo: el que alguien le escribió; si no, la frase que destaca en él, en el idioma en que se
// escribió; si ninguna, la fecha y las partes que más se movieron.
func ZoomNombre(ctx context.Context, c zoom.Capitulo) string {
	if t := c.Titulo; t != nil {
		if idioma.Actual(ctx) == idioma.ES {
			return t.ES
		}
		return t.EN
	}
	if c.Frase != "" { // puede ser una tarea que escribió jighub: sale en el idioma de quien mira
		return textos.TareaGuardada(ctx, c.Frase)
	}
	fecha := zoomFecha(ctx, c.Inicio.Local(), c.Fin.Local())
	// Las dos partes con más cambios.
	partes := slices.SortedStableFunc(slices.Values(c.Partes), func(a, b zoom.Parte) int { return b.Cambios - a.Cambios })
	var names []string
	for _, p := range partes {
		if n := zoomParteLlana(ctx, p.Nombre); len(names) < 2 && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	switch len(names) {
	case 0:
		return fecha
	case 1:
		return fecha + ": " + names[0]
	}
	return fecha + ": " + textos.ZoomY.T(ctx, names[0], names[1])
}

// zoomParteLlana es el nombre de una carpeta como se lee en una frase.
func zoomParteLlana(ctx context.Context, name string) string {
	switch name {
	case "api", "cli", "sdk", "mcp":
		return strings.ToUpper(name)
	case "mcpsrv":
		return "MCP"
	case "textos", "texts", "i18n", "locales":
		return textos.ZoomParteTextos.T(ctx)
	case "docs":
		return textos.ZoomParteDocs.T(ctx)
	case "db", "store", "migrations":
		return textos.ZoomParteBase.T(ctx)
	}
	return name
}

// zoomFecha es el día o los días de un capítulo, con el mes entero: «23 de diciembre», «December 23–24».
func zoomFecha(ctx context.Context, from, to time.Time) string {
	month := func(t time.Time) string { return textos.ZoomMeses[t.Month()-1].T(ctx) }
	day := func(t time.Time) string { return textos.ZoomDiaDe.T(ctx, month(t), t.Day()) }
	var out string
	switch y, m, d := from.Date(); {
	case to.Year() == y && to.Month() == m && to.Day() == d:
		out = day(from)
	case to.Year() == y && to.Month() == m:
		out = textos.ZoomDiasDe.T(ctx, month(from), from.Day(), to.Day())
	default:
		out = day(from) + " – " + day(to)
	}
	if to.Year() != time.Now().Year() {
		return textos.ZoomAnio.T(ctx, out, to.Year())
	}
	return out
}

type accionCabecera struct{ Label, Href, Icon string }

// historiaAcciones son las de la historia del proyecto entero.
func historiaAcciones(ctx context.Context, vm CodeHistoryVM) []accionCabecera {
	out := []accionCabecera{{textos.CodigoVerBuscarTexto.T(ctx), vm.L.TextHistory("", ""), "search"}}
	if vm.Proj.Trunk != "" {
		return out
	}
	if !vm.None() {
		out = append(out, accionCabecera{textos.CodigoVerCambioDesde.T(ctx), vbase.UnderHref(vm.Proj.Base(), 0, ""), "git-compare"})
	}
	return append(out, accionCabecera{textos.CodigoVerArchivosBorrados.T(ctx), DeletedHref(vm.Proj.Base(), ""), "file"})
}

// zoomAcciones son las del mapa de capítulos o las de un capítulo.
func zoomAcciones(ctx context.Context, vm CodeHistoryVM, z ZoomVM) []accionCabecera {
	if z.Nivel == 1 {
		return historiaAcciones(ctx, vm)
	}
	var out []accionCabecera
	if z.Anterior != "" {
		out = append(out, accionCabecera{textos.ZoomAnterior.T(ctx), z.Href(z.Anterior, ""), "chevron-left"})
	}
	if z.Siguiente != "" {
		out = append(out, accionCabecera{textos.ZoomSiguiente.T(ctx), z.Href(z.Siguiente, ""), "chevron-right"})
	}
	return append(out, accionCabecera{textos.ZoomQueCambio.T(ctx), z.comparaHref(), "git-compare"})
}

// diaCorto es el día sin el año cuando es el de ahora.
func diaCorto(ctx context.Context, t time.Time) string {
	d := idioma.Dia(ctx, t)
	if t.Year() != time.Now().Year() {
		return d
	}
	year := strconv.Itoa(t.Year())
	return strings.TrimSuffix(strings.TrimSuffix(d, ", "+year), " "+year) // «Dec 23, 2026» y «23 dic 2026»
}

// zoomDias y zoomHoras parten el tramo de un capítulo en dos renglones.
func zoomDias(ctx context.Context, from, to time.Time) string {
	a, b := diaCorto(ctx, from.Local()), diaCorto(ctx, to.Local())
	if a == b {
		return a
	}
	return a + " – " + b
}

func zoomHoras(from, to time.Time) string {
	a, b := from.Local().Format("15:04"), to.Local().Format("15:04")
	if a == b {
		return a
	}
	return a + " – " + b
}

// zoomTramo es el tramo en un solo renglón.
func zoomTramo(ctx context.Context, from, to time.Time) string {
	from, to = from.Local(), to.Local()
	if diaCorto(ctx, from) == diaCorto(ctx, to) {
		return diaCorto(ctx, from) + ", " + zoomHoras(from, to)
	}
	return zoomDias(ctx, from, to)
}

// zoomSinPedidoDetalle dice en cuántos grupos está lo que no tiene pedido y cuánto queda suelto.
func zoomSinPedidoDetalle(ctx context.Context, z ZoomVM) string {
	return textos.ZoomGrupos.T(ctx, len(z.Cap.Grupos)-z.Cap.NPedidos) + ", " + textos.ZoomSueltosN.T(ctx, len(z.Cap.Sueltos))
}

// grupos son los del capítulo que se enseñan, partidos en pedidos y el resto; faltan dice cuántos quedan sin enseñar.
func (z ZoomVM) grupos() (pedidos, resto []zoom.Grupo, faltan int) {
	for _, g := range z.Cap.Grupos {
		if g.Clase == zoom.ClasePedido {
			pedidos = append(pedidos, g)
		} else {
			resto = append(resto, g)
		}
	}
	if !z.Todos && len(resto) > ZoomGruposALaVista {
		faltan = len(resto) - ZoomGruposALaVista
		resto = resto[:ZoomGruposALaVista]
	}
	return pedidos, resto, faltan
}

func grupoTitulo(ctx context.Context, g zoom.Grupo) string {
	if g.Titulo == "" {
		return textos.ZoomSinTitulo.T(ctx)
	}
	if g.Clase == zoom.ClasePedido { // el título de un issue es de quien lo escribió
		return g.Titulo
	}
	return textos.TareaGuardada(ctx, g.Titulo)
}

// ZoomGrupoTitulo es el título de un grupo para las migas y la pestaña.
func ZoomGrupoTitulo(ctx context.Context, g zoom.Grupo) string { return grupoTitulo(ctx, g) }
