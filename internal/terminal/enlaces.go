package terminal

// ---- enlaces a mano entre cambios, issues y propuestas, y «citado desde» ----

import (
	"net/http"
	"strconv"
)

type enlaces struct {
	Links []struct {
		ID       int64  `json:"id"`
		Rel      string `json:"rel"`
		Incoming bool   `json:"incoming"`
		Ref      string `json:"ref"`
		Title    string `json:"title"`
	} `json:"links"`
}

func ordenesEnlaces() []orden {
	const ayudaPoner = "Enlaza a mano con «@12», «#7» o «proyecto@3». --relacion: relates (por defecto), fixes o follows. Pide permiso de entrar cambios."
	const ayudaCitas = "Desde dónde se cita: quién escribió @N, #N u org/proyecto#N apuntando aquí. Solo lo que puedes leer."
	rel := []string{"relacion"}
	return []orden{
		{ruta: "cambio citas", args: "<org/proyecto> <@N>", n: 2, hacer: (*peticion).cambioCitas, ayuda: ayudaCitas},
		{ruta: "issue citas", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).issueCitas, ayuda: ayudaCitas},
		{ruta: "propuesta citas", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).propuestaCitas, ayuda: ayudaCitas},
		{ruta: "cambio enlaces", args: "<org/proyecto> <@N>", n: 2, hacer: (*peticion).cambioEnlaces, ayuda: "Los enlaces puestos a mano de un cambio, con el id que pide «cambio desenlazar»."},
		{ruta: "cambio enlazar", args: "<org/proyecto> <@N> <destino>", opts: "[--relacion R]", n: 3, valores: rel, hacer: (*peticion).cambioEnlazar, ayuda: ayudaPoner},
		{ruta: "cambio desenlazar", args: "<org/proyecto> <@N> <id>", n: 3, hacer: (*peticion).cambioDesenlazar, ayuda: "Quita un enlace que salió de este cambio."},
		{ruta: "issue enlaces", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).issueEnlaces, ayuda: "Los enlaces puestos a mano de un issue, con el id que pide «issue desenlazar»."},
		{ruta: "issue enlazar", args: "<org/proyecto> <número> <destino>", opts: "[--relacion R]", n: 3, valores: rel, hacer: (*peticion).issueEnlazar, ayuda: ayudaPoner},
		{ruta: "issue desenlazar", args: "<org/proyecto> <número> <id>", n: 3, hacer: (*peticion).issueDesenlazar, ayuda: "Quita un enlace que salió de este issue."},
		{ruta: "propuesta enlaces", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).propuestaEnlaces, ayuda: "Los enlaces puestos a mano de una propuesta, con el id que pide «propuesta desenlazar»."},
		{ruta: "propuesta enlazar", args: "<org/proyecto> <número> <destino>", opts: "[--relacion R]", n: 3, valores: rel, hacer: (*peticion).propuestaEnlazar, ayuda: ayudaPoner},
		{ruta: "propuesta desenlazar", args: "<org/proyecto> <número> <id>", n: 3, hacer: (*peticion).propuestaDesenlazar, ayuda: "Quita un enlace que salió de esta propuesta."},
	}
}

func (p *peticion) pintaEnlaces(metodo, ruta string, cuerpo any) error {
	return hecho(p, metodo, ruta, nil, cuerpo, func(e enlaces) {
		if len(e.Links) == 0 {
			p.di("Sin enlaces puestos a mano.")
			return
		}
		for _, l := range e.Links {
			de := ""
			if l.Incoming {
				de = " (puesto desde " + linea(l.Ref) + ")"
			}
			p.di("[%d] %s %s %s%s", l.ID, linea(l.Rel), linea(l.Ref), linea(l.Title), de)
		}
	})
}

func (p *peticion) enlazar(ruta string) error {
	in := map[string]string{"target": p.args[2]}
	if v, ok := p.valores["relacion"]; ok {
		in["rel"] = v
	}
	return p.pintaEnlaces(http.MethodPost, ruta+"/links", in)
}

func (p *peticion) desenlazar(ruta string) error {
	id, err := strconv.ParseInt(p.args[2], 10, 64)
	if err != nil || id <= 0 {
		return uso("El id del enlace es el número que enseña «enlaces».")
	}
	return p.pintaEnlaces(http.MethodDelete, ruta+"/links/"+strconv.FormatInt(id, 10), nil)
}

func (p *peticion) cambioEnlaces() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return p.pintaEnlaces(http.MethodGet, ruta+"/links", nil)
}

func (p *peticion) cambioEnlazar() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return p.enlazar(ruta)
}

func (p *peticion) cambioDesenlazar() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return p.desenlazar(ruta)
}

func (p *peticion) issueEnlaces() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return p.pintaEnlaces(http.MethodGet, ruta+"/links", nil)
}

func (p *peticion) issueEnlazar() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return p.enlazar(ruta)
}

func (p *peticion) issueDesenlazar() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return p.desenlazar(ruta)
}

func (p *peticion) propuestaEnlaces() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return p.pintaEnlaces(http.MethodGet, ruta+"/links", nil)
}

func (p *peticion) propuestaEnlazar() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return p.enlazar(ruta)
}

func (p *peticion) propuestaDesenlazar() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return p.desenlazar(ruta)
}

type citas struct {
	CitedBy []struct {
		Ref   string `json:"ref"`
		Kind  string `json:"kind"`
		Title string `json:"title"`
		URL   string `json:"url"`
	} `json:"cited_by"`
}

func (p *peticion) pintaCitas(ruta string) error {
	return hecho(p, http.MethodGet, ruta+"/cited-by", nil, nil, func(c citas) {
		if len(c.CitedBy) == 0 {
			p.di("Nada que puedas leer lo cita.")
			return
		}
		for _, x := range c.CitedBy {
			p.di("%s (%s) %s %s", linea(x.Ref), linea(x.Kind), linea(x.Title), linea(x.URL))
		}
	})
}

func (p *peticion) cambioCitas() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return p.pintaCitas(ruta)
}

func (p *peticion) issueCitas() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return p.pintaCitas(ruta)
}

func (p *peticion) propuestaCitas() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return p.pintaCitas(ruta)
}
