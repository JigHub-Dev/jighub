package terminal

// Lo que destacó y las listas públicas de otra cuenta, y las listas de una organización: lo que enseñan sus páginas. Todo lo
// decide /api/v1.

import "net/http"

func ordenesListasAjenas() []orden {
	return []orden{
		{ruta: "cuenta destacados", args: "<nombre>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).cuentaDestacados,
			ayuda: "Lo que destacó una persona o un agente, solo de proyectos que puedes leer."},
		{ruta: "cuenta listas", args: "<nombre>", n: 1, hacer: (*peticion).cuentaListas, ayuda: "Las listas públicas de una persona o un agente."},
		{ruta: "organizacion listas", args: "<organización>", n: 1, hacer: (*peticion).orgListas, ayuda: "Las listas públicas de una organización."},
	}
}

type listasPublicas struct {
	Data []listaPropia `json:"data"`
}

func (p *peticion) pintarListasPublicas(l listasPublicas) {
	if len(l.Data) == 0 {
		p.di("No hay listas públicas.")
	}
	for _, x := range l.Data {
		p.di("%s", partes(linea(x.Slug), linea(x.Name), linea(x.Description)))
		for _, proyecto := range x.Projects {
			p.di("    %s", linea(proyecto))
		}
	}
}

func (p *peticion) cuentaListas() error {
	name, err := p.cuentaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, "/api/v1/users/"+name+"/lists", nil, nil, p.pintarListasPublicas)
}

func (p *peticion) orgListas() error {
	ruta, err := p.rutaOrg("/lists")
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, ruta, nil, nil, p.pintarListasPublicas)
}

func (p *peticion) cuentaDestacados() error {
	name, err := p.cuentaRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, "/api/v1/users/"+name+"/starred", q, nil, func(l struct {
		Data []struct {
			Project     string `json:"project"`
			Description string `json:"description"`
		} `json:"data"`
		Next string `json:"next_cursor"`
	}) {
		if len(l.Data) == 0 {
			p.di("No hay destacados que puedas leer.")
		}
		for _, x := range l.Data {
			p.di("%s", partes(linea(x.Project), linea(x.Description)))
		}
		if l.Next != "" {
			p.di("Hay más: --cursor %s", linea(l.Next))
		}
	})
}
