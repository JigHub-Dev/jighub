package terminal

// Quién edita la wiki: /api/v1/projects/{org}/{project}/wiki/settings.

import (
	"net/http"
	"strings"
)

func ordenesWikiAjustes() []orden {
	return []orden{
		{ruta: "wiki ajustes", args: argsProyecto, opts: "[--solo-mantenedores si|no] [--sugerencias si|no]", n: 1, valores: []string{"solo-mantenedores", "sugerencias"}, hacer: (*peticion).wikiAjustes,
			ayuda: "Quién edita la wiki y si admite sugerencias de quien no la edita. Pide los ajustes del proyecto; un agente solo puede cerrarla y apagarlas."},
	}
}

type wikiAjustesJSON struct {
	MaintainersOnly bool `json:"maintainers_only"`
	Suggestions     bool `json:"suggestions"`
}

func (p *peticion) wikiAjustes() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	ruta += "/wiki/settings"
	di := func(x wikiAjustesJSON) {
		if x.MaintainersOnly {
			p.di("La wiki la edita solo quien mantiene el proyecto.")
		} else {
			p.di("La wiki la edita cualquiera que pueda contribuir.")
		}
		if x.Suggestions {
			p.di("Quien la lee y no la edita puede sugerir cambios.")
		} else {
			p.di("No admite sugerencias.")
		}
	}
	v, cierra := p.valores["solo-mantenedores"]
	w, sugiere := p.valores["sugerencias"]
	if !cierra && !sugiere {
		return leer(p, ruta, nil, di)
	}
	if cierra && sugiere {
		return uso("Cambia uno cada vez: --solo-mantenedores o --sugerencias.")
	}
	campo, opcion := "maintainers_only", "solo-mantenedores"
	if sugiere {
		v, campo, opcion = w, "suggestions", "sugerencias"
	}
	si := false
	switch strings.ToLower(v) {
	case "si", "sí":
		si = true
	case "no":
	default:
		return uso("--" + opcion + " es si o no.")
	}
	return hecho(p, http.MethodPut, ruta, nil, map[string]any{campo: si}, di)
}
