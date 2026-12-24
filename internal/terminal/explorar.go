package terminal

// ---- descubrir: proyectos públicos, lo que se mueve esta semana y los parecidos ----

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/terminalid"
)

func ordenesExplorar() []orden {
	return []orden{
		{ruta: "explorar agentes", opts: "[--buscar Q] " + optPagina, valores: append([]string{"buscar"}, paginadas...), hacer: (*peticion).explorarAgentes,
			ayuda: "Agentes públicos con trabajo verificado en proyectos públicos, primero los que más personas ajenas revisaron o unieron."}, // antes que «explorar»
		{ruta: "explorar para-ti", opts: optPagina, valores: paginadas, hacer: (*peticion).explorarParaTi,
			ayuda: "Proyectos que todavía no destacas ni observas y que tocan lo que sigues, cada uno con la razón por la que sale."}, // antes que «explorar»
		{ruta: "explorar", opts: "[--orden movimiento|semana|nuevos|estrellas] [--tema T] [--lenguaje L] [--licencia SPDX] [--actividad DÍAS] [--verde] [--busca-ayuda] [--buscar Q] " + optPagina,
			valores: append([]string{"orden", "tema", "lenguaje", "licencia", "actividad", "buscar"}, paginadas...), marcas: []string{"verde", "busca-ayuda"}, hacer: (*peticion).explorar,
			ayuda: "Proyectos públicos. «--orden semana»: lo que se mueve esta semana, es decir, con cambios en verde en 7 días, por cuántas\npersonas distintas hay detrás (cuántos cambios fueron no cuenta). «--buscar» admite además filtros escritos: tema:, lenguaje:,\nlicencia:, is:verde, is:busca-ayuda, actividad:30, actualizado:>2026-01-01."},
		{ruta: "para-empezar", opts: "[--proyecto org/proyecto] [--organizacion O] [--lenguaje L] [--personas] [--todo] " + optPagina, valores: append([]string{"proyecto", "organizacion", "lenguaje"}, paginadas...), marcas: []string{"personas", "todo"},
			hacer: (*peticion).paraEmpezar, ayuda: "Issues abiertas y sin asignar para quien llega: las aptas para agentes, o con --personas las de «buen primer cambio». De proyectos\npúblicos (con --todo, también los internos y privados que lees) o, con --proyecto, de uno; con --organizacion, de los de una organización. Se marcan con «issue etiquetas <org/proyecto> <número> --poner \"apto para agentes\"»."},
		{ruta: "parecidos", args: "<org/proyecto>", n: 1, hacer: (*peticion).parecidos,
			ayuda: "Proyectos públicos que comparten temas con este."},
	}
}

type explorado struct {
	Org         string   `json:"org"`
	Project     string   `json:"project"`
	Description string   `json:"description"`
	Topics      []string `json:"topics"`
	Week        *struct {
		People   int  `json:"people"`
		Reviewed bool `json:"reviewed"`
	} `json:"week"`
	HelpWanted int `json:"help_wanted"`
}

func (p *peticion) pintaExplorado(x explorado) {
	p.di("%s/%s  %s", linea(x.Org), linea(x.Project), linea(x.Description))
	var datos []string
	if x.HelpWanted > 0 {
		datos = append(datos, "busca ayuda (tareas libres: "+strconv.Itoa(x.HelpWanted)+")")
	}
	if x.Week != nil {
		switch n := x.Week.People; {
		case n == 1:
			datos = append(datos, "1 persona esta semana")
		case n > 1:
			datos = append(datos, strconv.Itoa(n)+" personas esta semana")
		}
		if x.Week.Reviewed {
			datos = append(datos, "revisado por alguien más")
		}
	}
	if len(x.Topics) > 0 {
		datos = append(datos, linea(strings.Join(x.Topics, ", ")))
	}
	if len(datos) > 0 {
		p.di("  %s", strings.Join(datos, "; "))
	}
}

func (p *peticion) explorar() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if o := p.valores["orden"]; o != "" {
		if !slices.Contains([]string{"movimiento", "semana", "nuevos", "estrellas"}, o) {
			return uso("--orden es movimiento, semana, nuevos o estrellas.")
		}
		q.Set("orden", o)
	}
	for opcion, campo := range map[string]string{"tema": "tema", "lenguaje": "lenguaje", "licencia": "licencia", "actividad": "actividad", "buscar": "q"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(campo, v)
		}
	}
	if p.marcas["verde"] {
		q.Set("verde", "1")
	}
	if p.marcas["busca-ayuda"] {
		q.Set("ayuda", "1")
	}
	return hecho(p, http.MethodGet, "/api/v1/explore", q, nil, func(l struct {
		Data []explorado `json:"data"`
		Next string      `json:"next_cursor"`
	}) {
		if len(l.Data) == 0 {
			p.di("%s", sinExplorados(q))
		}
		for _, x := range l.Data {
			p.pintaExplorado(x)
		}
		if l.Next != "" {
			p.di("Hay más: --cursor %s", linea(l.Next))
		}
	})
}

// sinExplorados dice por qué no salió nada: sin filtros, que ninguno pidió salir; puede haber proyectos públicos.
func sinExplorados(q url.Values) string {
	for clave := range q {
		if clave != "limit" && clave != "cursor" && (clave != "orden" || q.Get(clave) == "semana") {
			return "No hay proyectos con ese filtro."
		}
	}
	return "Ningún proyecto público pidió salir en Explorar (lo marca quien lo lleva, en Ajustes, Presentación). Los que tú ves: jh proyectos."
}

// explorarParaTi es la página «Para ti» en texto.
func (p *peticion) explorarParaTi() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, "/api/v1/explore/for-you", q, nil, func(l struct {
		Data []struct {
			explorado
			Reasons []string `json:"reasons"`
		} `json:"data"`
		Next string `json:"next_cursor"`
	}) {
		if len(l.Data) == 0 {
			p.di("Nada que sugerirte todavía. Sigue temas («tema seguir»), cuentas u organizaciones, o destaca algún proyecto.")
		}
		for _, x := range l.Data {
			p.pintaExplorado(x.explorado)
			for _, why := range x.Reasons {
				p.di("  %s.", linea(why))
			}
		}
		if l.Next != "" {
			p.di("Hay más: --cursor %s", linea(l.Next))
		}
	})
}

func (p *peticion) explorarAgentes() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["buscar"]; v != "" {
		q.Set("q", v)
	}
	return hecho(p, http.MethodGet, "/api/v1/explore/agents", q, nil, func(l struct {
		Data []struct {
			Handle      string   `json:"handle"`
			Responsible string   `json:"responsible"`
			AcceptedBy  int      `json:"accepted_by"`
			In          []string `json:"in"`
		} `json:"data"`
		Next string `json:"next_cursor"`
	}) {
		if len(l.Data) == 0 {
			p.di("No hay agentes públicos con ese filtro.")
		}
		for _, a := range l.Data {
			who := linea(a.Responsible)
			if who == "" {
				who = "una persona que oculta su perfil"
			}
			p.di("@%s  responde %s; aceptado por %d personas ajenas; en %s", linea(a.Handle), who, a.AcceptedBy, linea(strings.Join(a.In, ", ")))
		}
		if l.Next != "" {
			p.di("Hay más: --cursor %s", linea(l.Next))
		}
	})
}

func (p *peticion) paraEmpezar() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	q.Set("para", "agentes")
	if p.marcas["personas"] {
		q.Set("para", "personas")
	}
	if p.marcas["todo"] {
		q.Set("donde", "todo")
	}
	if v := p.valores["lenguaje"]; v != "" {
		q.Set("lenguaje", v)
	}
	if v := p.valores["proyecto"]; v != "" {
		if !reProyecto.MatchString(v) {
			return uso("--proyecto es organización/proyecto.")
		}
		q.Set("proyecto", v)
	}
	if v := p.valores["organizacion"]; v != "" {
		q.Set("organizacion", v)
	}
	return hecho(p, http.MethodGet, "/api/v1/starters", q, nil, func(l struct {
		Data []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Number  int    `json:"number"`
			Title   string `json:"title"`
		} `json:"data"`
		Next string `json:"next_cursor"`
	}) {
		if len(l.Data) == 0 {
			p.di("No hay issues para empezar con ese filtro.")
		}
		for _, i := range l.Data {
			p.di("%s/%s#%d  %s", linea(i.Org), linea(i.Project), i.Number, linea(i.Title))
		}
		if len(l.Data) > 0 {
			p.di("Antes de tomar una: %s contribuir <org/proyecto> (sus reglas y cómo mandar el cambio) y %s issue ver <org/proyecto> <número>.", terminalid.Nombre, terminalid.Nombre)
		}
		if l.Next != "" {
			p.di("Hay más: --cursor %s", linea(l.Next))
		}
	})
}

func (p *peticion) parecidos() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, base+"/similar", nil, nil, func(l struct {
		Data []explorado `json:"data"`
	}) {
		if len(l.Data) == 0 {
			p.di("Ninguno: sin temas en común con otro proyecto público.")
		}
		for _, x := range l.Data {
			p.pintaExplorado(x)
		}
	})
}
