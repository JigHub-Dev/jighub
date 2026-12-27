package terminal

// `jh propuesta sugeridos`: a quién pedirle la revisión según CODEOWNERS y la autoría.

import "strings"

func ordenesRevisoresSugeridos() []orden {
	return []orden{
		{ruta: "propuesta sugeridos", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).propuestaSugeridos,
			ayuda: "A quién pedirle la revisión según CODEOWNERS y según quién escribió lo que la propuesta cambia. Pídela con «propuesta revisores --poner»."},
	}
}

type sugeridosAPI struct {
	Suggested []struct {
		User   string   `json:"user"`
		Paths  []string `json:"paths"`
		Status string   `json:"status"`
	} `json:"suggested"`
	Codeowners bool   `json:"has_codeowners"`
	Unread     string `json:"unread_reason"`
	Unowned    int    `json:"unowned_paths"`
	Partial    bool   `json:"partial"`
	Authors    []struct {
		User   string `json:"user"`
		Reason string `json:"reason"`
	} `json:"by_authorship"`
	AuthorPartial bool `json:"authorship_partial"`
}

func (p *peticion) propuestaSugeridos() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/suggested-reviewers", nil, func(x sugeridosAPI) {
		switch {
		case !x.Codeowners:
			p.di("El proyecto no tiene CODEOWNERS.")
		case x.Unread != "":
			p.di("CODEOWNERS no se pudo leer entero: %s.", linea(x.Unread))
		case len(x.Suggested) == 0:
			p.di("Ninguna ruta de la propuesta tiene responsable.")
		default:
			for _, o := range x.Suggested {
				p.di("%s", partes(linea(o.User), p.enClaro(o.Status), linea(strings.Join(o.Paths, ", "))))
			}
			if x.Unowned > 0 {
				p.di("Rutas sin responsable: %d.", x.Unowned)
			}
			if x.Partial {
				p.di("Puede haber más responsables: la propuesta pasa de los topes y las sugerencias salen de una parte.")
			}
		}
		if len(x.Authors) > 0 {
			p.di("Por autoría:")
			for _, a := range x.Authors {
				p.di("%s", partes(linea(a.User), linea(a.Reason)))
			}
		}
		if x.AuthorPartial {
			p.di("La autoría sale de una parte de los archivos.")
		}
	})
}
