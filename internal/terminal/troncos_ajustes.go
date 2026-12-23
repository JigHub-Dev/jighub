package terminal

// Los ajustes de troncos: /api/v1/projects/{org}/{project}/trunk-settings.

import (
	"net/http"
	"strconv"
)

func ordenesTroncoAjustes() []orden {
	return []orden{
		{ruta: "tronco ajustes", args: argsProyecto, opts: "[--por-responsable N] [--proposito-principal T]", n: 1,
			valores: []string{"por-responsable", "proposito-principal"}, hacer: (*peticion).troncoAjustes,
			ayuda: "El cupo de troncos por responsable y el propósito de principal; con las opciones los cambia. Pide los ajustes del proyecto, y un agente no sube el cupo."},
	}
}

type troncoAjustesJSON struct {
	PerOwner         int    `json:"per_owner"`
	PrincipalPurpose string `json:"principal_purpose"`
}

func (p *peticion) troncoAjustes() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	ruta += "/trunk-settings"
	di := func(x troncoAjustesJSON) {
		p.di("Troncos abiertos por responsable: %d", x.PerOwner)
		if x.PrincipalPurpose != "" {
			p.di("Propósito de principal: %s", linea(x.PrincipalPurpose))
		}
	}
	cuerpo := map[string]any{}
	if v, ok := p.valores["por-responsable"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return uso("--por-responsable es un número.")
		}
		cuerpo["per_owner"] = n
	}
	if v, ok := p.valores["proposito-principal"]; ok {
		cuerpo["principal_purpose"] = v
	}
	if len(cuerpo) == 0 {
		return leer(p, ruta, nil, di)
	}
	return hecho(p, http.MethodPatch, ruta, nil, cuerpo, di)
}
