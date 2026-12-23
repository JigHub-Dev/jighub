package terminal

// Los tipos de issue de una organización: /api/v1/orgs/{org}/issue-types. Valida y da permiso el servidor.

import (
	"net/http"
	"net/url"
)

const pideTiposDeIssue = "Pide marcar «tipos de issue» al aprobar la terminal (jh entrar) o al crear el token, y que tú (o quien responde por el\nagente) seas dueño."

func ordenesTiposDeIssue() []orden {
	return []orden{
		{ruta: "organizacion tipos", args: "<org>", n: 1, hacer: (*peticion).tiposDeIssue,
			ayuda: "Los tipos de issue de la organización, con su color y cuántos issues tiene cada uno. " + pideTiposDeIssue},
		{ruta: "organizacion tipo-crear", args: "<org> <nombre> <color>", n: 3, hacer: (*peticion).tipoCrear,
			ayuda: "Crea un tipo; el color son seis cifras hexadecimales. " + pideTiposDeIssue},
		{ruta: "organizacion tipo-editar", args: "<org> <tipo>", opts: "[--nombre N] [--color HEX]", n: 2, valores: []string{"nombre", "color"}, hacer: (*peticion).tipoEditar,
			ayuda: "Cambia el nombre o el color; los issues que lo tienen enseñan el nuevo. " + pideTiposDeIssue},
		{ruta: "organizacion tipo-borrar", args: "<org> <tipo>", opts: "[--confirmar]", n: 2, marcas: []string{"confirmar"}, hacer: (*peticion).tipoBorrar,
			ayuda: "Borra un tipo: sus issues quedan sin él. Sin --confirmar solo dice cuántos son. " + pideTiposDeIssue},
	}
}

type tipoDeIssueJSON struct {
	Name   string `json:"name"`
	Color  string `json:"color"`
	Issues int    `json:"issues"`
	URL    string `json:"url"` // solo al crearlo
}

func (p *peticion) tiposBase() (string, error) {
	if !reOrg.MatchString(p.args[0]) {
		return "", uso("La organización se escribe por su nombre corto.")
	}
	return "/api/v1/orgs/" + url.PathEscape(p.args[0]) + "/issue-types", nil
}

func (p *peticion) pintaTipo(t tipoDeIssueJSON) {
	p.di("%s  #%s  %d issues", linea(t.Name), linea(t.Color), t.Issues)
}

func (p *peticion) tiposDeIssue() error {
	base, err := p.tiposBase()
	if err != nil {
		return err
	}
	return leer(p, base, nil, func(ts []tipoDeIssueJSON) {
		if len(ts) == 0 {
			p.di("No hay tipos de issue.")
		}
		for _, t := range ts {
			p.pintaTipo(t)
		}
	})
}

func (p *peticion) tipoCrear() error {
	base, err := p.tiposBase()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, base, nil, map[string]any{"name": p.args[1], "color": p.args[2]}, func(t tipoDeIssueJSON) {
		p.pintaTipo(t)
		if t.URL != "" {
			p.di("%s", linea(t.URL))
		}
	})
}

func (p *peticion) tipoEditar() error {
	base, err := p.tiposBase()
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	if v, ok := p.valores["nombre"]; ok {
		cuerpo["name"] = v
	}
	if v, ok := p.valores["color"]; ok {
		cuerpo["color"] = v
	}
	if len(cuerpo) == 0 {
		return uso("No hay nada que cambiar: --nombre o --color.")
	}
	return hecho(p, http.MethodPatch, base+"/"+url.PathEscape(p.args[1]), nil, cuerpo, p.pintaTipo)
}

func (p *peticion) tipoBorrar() error {
	base, err := p.tiposBase()
	if err != nil {
		return err
	}
	q := url.Values{}
	if p.marcas["confirmar"] {
		q.Set("confirm", "true")
	}
	return hecho(p, http.MethodDelete, base+"/"+url.PathEscape(p.args[1]), q, nil, func(x struct {
		Removed bool   `json:"removed"`
		Name    string `json:"name"`
		Issues  int    `json:"issues"`
	}) {
		if x.Removed {
			p.di("Borrado %s: %d issues quedaron sin tipo.", linea(x.Name), x.Issues)
			return
		}
		p.di("%s lo tienen %d issues. No se ha borrado nada: repite con --confirmar.", linea(x.Name), x.Issues)
	})
}
