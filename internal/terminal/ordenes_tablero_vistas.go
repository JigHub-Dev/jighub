package terminal

// Lo que un tablero enseña además de sus ítems: el cronograma y las cifras de las gráficas. Solo lee.

import (
	"net/url"
	"strconv"
)

func ordenesTableroVistas() []orden {
	const t = "<organización> <número>"
	return []orden{
		{ruta: "tablero cronograma", args: t, opts: "[--filtro Q] [--fecha CAMPO] [--inicio CAMPO] [--limite N]", n: 2, valores: []string{"filtro", "fecha", "inicio", "limite"}, hacer: (*peticion).tableroCronograma,
			ayuda: "Los ítems de un tablero por fecha (un campo de fecha, la iteración o el hito) y los hitos con fecha. --fecha e --inicio dicen qué\ncampos usar."},
		{ruta: "tablero graficas", args: t, opts: "[--por CAMPO] [--filtro Q]", n: 2, valores: []string{"por", "filtro"}, hacer: (*peticion).tableroGraficas,
			ayuda: "El reparto de los ítems (por apertura, persona, tipo, proyecto, hito o un campo) y lo hecho en cada iteración."},
	}
}

func (p *peticion) tableroCronograma() error {
	ruta, err := p.tableroRuta("schedule")
	if err != nil {
		return err
	}
	q := url.Values{}
	for opcion, clave := range map[string]string{"filtro": "q", "fecha": "date", "inicio": "start"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(clave, v)
		}
	}
	if v, ok := p.valores["limite"]; ok {
		n, err := numero(v, "--limite")
		if err != nil || n > 500 {
			return uso("--limite va de 1 a 500.")
		}
		q.Set("limit", v)
	}
	return leer(p, ruta, q, func(x struct {
		Items []struct {
			Title    string  `json:"title"`
			Project  string  `json:"project"`
			Number   int     `json:"number"`
			State    string  `json:"state"`
			StartsOn *string `json:"starts_on"`
			EndsOn   *string `json:"ends_on"`
		} `json:"items"`
		Milestones []struct {
			Project string `json:"project"`
			Title   string `json:"title"`
			DueOn   string `json:"due_on"`
			Total   int    `json:"total"`
			Closed  int    `json:"closed"`
			Late    bool   `json:"late"`
		} `json:"milestones"`
		Truncated bool `json:"truncated"`
	}) {
		for _, i := range x.Items {
			cuando, ref := "sin fecha", "borrador"
			switch {
			case i.StartsOn != nil && i.EndsOn != nil:
				cuando = linea(*i.StartsOn) + " a " + linea(*i.EndsOn)
			case i.EndsOn != nil:
				cuando = linea(*i.EndsOn)
			case i.StartsOn != nil:
				cuando = "desde " + linea(*i.StartsOn)
			}
			if i.Number > 0 {
				ref = linea(i.Project) + "#" + strconv.Itoa(i.Number)
			}
			p.di("%s", partes(cuando, ref, enClaro(i.State), linea(i.Title)))
		}
		for _, m := range x.Milestones {
			tarde := ""
			if m.Late {
				tarde = "vencido"
			}
			p.di("%s", partes("Hito "+linea(m.DueOn), linea(m.Project), linea(m.Title), strconv.Itoa(m.Closed)+" de "+strconv.Itoa(m.Total), tarde))
		}
		if len(x.Items)+len(x.Milestones) == 0 {
			p.di("No hay ítems que enseñar.")
		}
		if x.Truncated {
			p.di("Falta parte: filtra o sube --limite.")
		}
	})
}

func (p *peticion) tableroGraficas() error {
	ruta, err := p.tableroRuta("charts")
	if err != nil {
		return err
	}
	q := url.Values{}
	for opcion, clave := range map[string]string{"filtro": "q", "por": "by"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(clave, v)
		}
	}
	return leer(p, ruta, q, func(x struct {
		Label string `json:"label"`
		Rows  []struct {
			Label  string `json:"label"`
			Open   int    `json:"open"`
			Closed int    `json:"closed"`
			Total  int    `json:"total"`
		} `json:"rows"`
		Total      int `json:"total_items"`
		Closed     int `json:"closed_items"`
		Iterations []struct {
			Title   string `json:"title"`
			Current bool   `json:"current"`
			Total   int    `json:"total"`
			Closed  int    `json:"closed"`
		} `json:"iterations"`
	}) {
		p.di("%d ítems, %d hechos. Por %s:", x.Total, x.Closed, linea(x.Label))
		for _, r := range x.Rows {
			p.di("  %s: %d (abiertos %d, hechos %d)", linea(r.Label), r.Total, r.Open, r.Closed)
		}
		for _, i := range x.Iterations {
			actual := ""
			if i.Current {
				actual = "en curso"
			}
			p.di("%s", partes(linea(i.Title), strconv.Itoa(i.Closed)+" de "+strconv.Itoa(i.Total), actual))
		}
	})
}
