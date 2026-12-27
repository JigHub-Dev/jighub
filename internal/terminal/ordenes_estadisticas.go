package terminal

import (
	"net/url"
	"strconv"
	"time"
)

func ordenesEstadisticas() []orden {
	return []orden{
		{ruta: "estadisticas coste", args: "<org/proyecto>", opts: "[--dias 7|30|90]", n: 1, valores: []string{"dias"}, hacer: (*peticion).estadisticasCoste,
			ayuda: "Los diez issues con más tokens declarados y cuánto del gasto no se puede atribuir a ninguno. Sin --dias, los últimos 30. Solo miembros."},
		{ruta: "estadisticas csv", args: "<org/proyecto>", opts: "[--dias 7|30|90] [--tronco T]", n: 1, valores: []string{"dias", "tronco"}, sinJSON: true, hacer: (*peticion).estadisticasCSV,
			ayuda: "Las estadísticas de los cambios de un proyecto en CSV: total, lands por día y por agente, carpeta y (si eres miembro)\npersona. Sin --dias, los últimos 30; sin --tronco, principal. Se guarda redirigiendo: jh estadisticas csv org/proyecto > cifras.csv"},
		{ruta: "estadisticas issues", args: "<org/proyecto>", opts: "[--dias 7|30|90]", n: 1, valores: []string{"dias"}, hacer: (*peticion).estadisticasIssues,
			ayuda: "Cuánto se abre y se cierra, cuánto se tarda en resolver y en contestar, quién cierra y qué se acumula abierto.\nSin --dias, los últimos 30. Solo miembros."},
		{ruta: "estadisticas revision", args: "<org/proyecto>", opts: "[--dias 7|30|90] [--csv]", n: 1, valores: []string{"dias"}, marcas: []string{"csv"}, hacer: (*peticion).estadisticasRevision,
			ayuda: "Cuánto de lo que entra lo mira una persona, cuánto tardan la primera revisión, la aprobación y la unión (mediana y p90,\ntambién por semanas), qué propuestas llevan más esperando y a quién, y cuántas veces se entró sin check o en congelación.\nSin --dias, los últimos 30. Con --csv, el archivo. Con --json, todo tal cual. Solo miembros."},
		{ruta: "estadisticas verde", args: "<org/proyecto>", opts: "[--dias 7|30|90]", n: 1, valores: []string{"dias"}, hacer: (*peticion).estadisticasVerde,
			ayuda: "Qué parte del tiempo estuvo el tronco en verde y la reversión en total, por agente y por modelo. Sin --dias, los últimos 30."},
	}
}

func (p *peticion) estadisticasCSV() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{"format": {"csv"}}
	if v, ok := p.valores["dias"]; ok {
		n, err := numero(v, "--dias")
		if err != nil || (n != 7 && n != 30 && n != 90) {
			return uso("--dias es 7, 30 o 90.")
		}
		q.Set("days", strconv.FormatUint(n, 10))
	}
	if t := p.valores["tronco"]; t != "" {
		q.Set("trunk", t)
	}
	return p.bajarCortable(ruta+"/stats", q, p.tr("Pide menos días con --dias 7."))
}

func (p *peticion) estadisticasVerde() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if v, ok := p.valores["dias"]; ok {
		n, err := numero(v, "--dias")
		if err != nil || (n != 7 && n != 30 && n != 90) {
			return uso("--dias es 7, 30 o 90.")
		}
		q.Set("days", strconv.FormatUint(n, 10))
	}
	type grupo struct {
		Name      string `json:"name"`
		Entered   int    `json:"entered"`
		Reverted  int    `json:"reverted"`
		Reapplied int    `json:"reapplied"`
	}
	return leer(p, base+"/stats/reliability", q, func(x struct {
		Days    int      `json:"days"`
		Enabled bool     `json:"verification_enabled"`
		Percent *float64 `json:"green_percent"`
		Broken  *int64   `json:"broken_seconds"`
		Red     bool     `json:"red"`
		Reverts *struct {
			Entered   int     `json:"entered"`
			Reverted  int     `json:"reverted"`
			Reapplied int     `json:"reapplied"`
			Agents    []grupo `json:"agents"`
			Models    []grupo `json:"models"`
		} `json:"reverts"`
	}) {
		switch {
		case !x.Enabled:
			p.di("La verificación está apagada: no hay verde que medir.")
		case x.Percent == nil:
			p.di("Todavía no hay verde que medir.")
		default:
			var roto int64
			if x.Broken != nil {
				roto = *x.Broken
			}
			p.di("En verde el %.1f %% de los últimos %d días; roto %s.", *x.Percent, x.Days, (time.Duration(roto) * time.Second).String())
		}
		if x.Red {
			p.di("Ahora está en rojo.")
		}
		rv := x.Reverts
		if rv == nil {
			p.di("jig no respondió la reversión.")
			return
		}
		p.di("Entraron %d, revertidos %d, reaplicados %d.", rv.Entered, rv.Reverted, rv.Reapplied)
		tabla := func(titulo string, filas []grupo) {
			if len(filas) == 0 {
				return
			}
			p.di("\n%s:", titulo)
			for _, g := range filas {
				p.di("  %s: entraron %d, revertidos %d, reaplicados %d", linea(g.Name), g.Entered, g.Reverted, g.Reapplied)
			}
		}
		tabla(p.tr("Por agente"), rv.Agents)
		tabla(p.tr("Por modelo"), rv.Models)
	})
}
