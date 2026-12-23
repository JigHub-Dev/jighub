package terminal

// El diseño propio del perfil o de la página de una organización: /api/v1/user/design y /api/v1/orgs/{org}/design.

import (
	"net/http"
	"net/url"
)

var disenoAcciones = map[string]string{"importar": "import", "publicar": "publish", "normal": "unpublish", "deshacer": "undo"}

func ordenesDiseno() []orden {
	return []orden{
		{ruta: "diseno", args: "[importar|publicar|normal|deshacer]", opts: "[--org O]", mas: 1, valores: []string{"org"}, hacer: (*peticion).diseno,
			ayuda: "El diseño propio de tu perfil, o con --org el de la página de una organización. «importar» trae perfil.html y perfil.css del proyecto «perfil»; «publicar» los deja a la vista."},
	}
}

func (p *peticion) diseno() error {
	ruta := "/api/v1/user/design"
	if org, ok := p.valores["org"]; ok {
		if !reOrg.MatchString(org) {
			return uso("La organización se escribe por su nombre corto.")
		}
		ruta = "/api/v1/orgs/" + url.PathEscape(org) + "/design"
	}
	di := func(x struct {
		Draft     bool     `json:"draft"`
		Published bool     `json:"published"`
		Withdrawn bool     `json:"withdrawn"`
		Warnings  []string `json:"warnings"`
	}) {
		switch {
		case x.Withdrawn:
			p.di("La instalación retiró este diseño: no se ve.")
		case x.Published:
			p.di("Se ve el diseño propio.")
		default:
			p.di("Se ve el diseño normal.")
		}
		if x.Draft {
			p.di("Hay un borrador guardado.")
		}
		for _, w := range x.Warnings {
			p.di("Aviso: %s", linea(w))
		}
	}
	if len(p.args) == 0 {
		return leer(p, ruta, nil, di)
	}
	action, known := disenoAcciones[p.args[0]]
	if !known {
		return uso("Es importar, publicar, normal o deshacer.")
	}
	return hecho(p, http.MethodPost, ruta, nil, map[string]any{"action": action}, di)
}
