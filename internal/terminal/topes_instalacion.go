package terminal

// Topes de toda la instalación: /api/v1/instance/caps. Solo para la persona que la administra; desde aquí solo se endurecen.

import "net/http"

var ordenTopes = orden{ruta: "instalacion topes", hacer: (*peticion).instalacionTopes,
	ayuda: "Los topes de toda la instalación: visibilidad máxima, modo privado y días que puede durar un token.\nSolo para quien administra la instalación, con un token sin recortar."}

var ordenTopesPoner = orden{ruta: "instalacion topes poner", opts: "[--visibilidad internal|private] [--privado] [--dias-token N] [--cerrar]",
	valores: []string{"visibilidad", "dias-token"}, marcas: []string{"privado", "cerrar"}, hacer: (*peticion).instalacionTopesPoner,
	ayuda: "Endurece los topes de toda la instalación; ninguna organización puede saltárselos. --cerrar acepta que se cierre lo que hoy se ve más.\nAflojarlos o quitarlos solo se hace desde el servidor: jighub admin topes.\nSolo para quien administra la instalación, con un token sin recortar que lleve instance.manage."}

type topesDeInstalacion struct {
	MaxVisibility string `json:"max_visibility"`
	PrivateMode   bool   `json:"private_mode"`
	MaxTokenDays  int    `json:"max_token_days"`
	Closed        *struct {
		Projects int `json:"projects"`
		Boards   int `json:"boards"`
		Snippets int `json:"snippets"`
	} `json:"closed"`
}

func (p *peticion) diTopes(x topesDeInstalacion) {
	p.di("Visibilidad máxima: %s", linea(x.MaxVisibility))
	p.di("Modo privado: %s", siNo(x.PrivateMode))
	if x.MaxTokenDays == 0 {
		p.di("Token: sin tope de días.")
	} else {
		p.di("Token: como mucho %d días.", x.MaxTokenDays)
	}
	if c := x.Closed; c != nil && c.Projects+c.Boards+c.Snippets > 0 {
		p.di("Cerrado: %d proyectos, %d tableros y %d fragmentos.", c.Projects, c.Boards, c.Snippets)
	}
}

func (p *peticion) instalacionTopes() error {
	return hecho(p, http.MethodGet, "/api/v1/instance/caps", nil, nil, p.diTopes)
}

func (p *peticion) instalacionTopesPoner() error {
	body := map[string]any{}
	if v := p.valores["visibilidad"]; v != "" {
		body["max_visibility"] = v
	}
	if p.marcas["privado"] {
		body["private_mode"] = true
	}
	if v := p.valores["dias-token"]; v != "" {
		n, err := numero(v, "--dias-token")
		if err != nil {
			return err
		}
		body["max_token_days"] = n
	}
	if len(body) == 0 {
		return uso("Di qué tope poner: --visibilidad, --privado o --dias-token.")
	}
	if p.marcas["cerrar"] {
		body["confirm"] = true
	}
	return hecho(p, http.MethodPut, "/api/v1/instance/caps", nil, body, p.diTopes)
}
