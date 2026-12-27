package terminal

// La suscripción al correo del resumen: cada cuánto, a qué hora, en qué zona y de qué proyectos.

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/terminalid"
)

var ordenResumenCorreo = orden{ruta: "avisos resumen-correo", args: "[nunca|dia|semana]", opts: "[--hora H] [--zona Z] [--proyectos org/a,org/b | --todos]", n: 0, mas: 1,
	valores: []string{"hora", "zona", "proyectos"}, marcas: []string{"todos"}, hacer: (*peticion).resumenCorreo,
	ayuda: "El correo con lo que hizo el enjambre: nunca, cada día o cada semana; --hora (0 a 23) en la zona de --zona (como America/Bogota); de los proyectos\nde --proyectos, o de --todos. Lo que no se diga se queda como está; sin nada, lo enseña. Solo llega si pasó algo. Cambiarlo es cosa de la persona."}

var frecuenciaCorreo = map[string]string{"nunca": "nunca", "dia": "cada día", "semana": "cada semana"}

func (p *peticion) lineaResumenCorreo(frecuencia string) {
	if dicha := p.tr(frecuenciaCorreo[frecuencia]); dicha != "" {
		p.di("Resumen por correo: %s (se cambia con «%s avisos resumen-correo»).", dicha, terminalid.Nombre)
	}
}

func (p *peticion) resumenCorreo() error {
	cuerpo := map[string]any{}
	if len(p.args) > 0 {
		if frecuenciaCorreo[p.args[0]] == "" {
			return uso("La frecuencia es nunca, dia o semana.")
		}
		cuerpo["frequency"] = p.args[0]
	}
	if v, hay := p.valores["hora"]; hay {
		hora, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || hora < 0 || hora > 23 {
			return uso("--hora es un número de 0 a 23.")
		}
		cuerpo["hour"] = hora
	}
	if v, hay := p.valores["zona"]; hay {
		cuerpo["timezone"] = strings.TrimSpace(v)
	}
	v, hay := p.valores["proyectos"]
	switch {
	case hay && p.marcas["todos"]:
		return uso("--proyectos y --todos no van juntos.")
	case hay:
		proyectos := porComas(v)
		if len(proyectos) == 0 {
			return uso("--proyectos lleva «org/proyecto», separados por comas; para todos, --todos.")
		}
		cuerpo["projects"] = proyectos
	case p.marcas["todos"]:
		cuerpo["projects"] = []string{}
	}
	metodo, envio := http.MethodPut, any(cuerpo)
	if len(cuerpo) == 0 {
		metodo, envio = http.MethodGet, nil
	}
	return hecho(p, metodo, "/api/v1/user/today/email", nil, envio, func(r struct {
		Frequency   string   `json:"frequency"`
		Hour        int      `json:"hour"`
		Timezone    string   `json:"timezone"`
		AllProjects bool     `json:"all_projects"`
		Projects    []string `json:"projects"`
	}) {
		p.lineaResumenCorreo(r.Frequency)
		cuales := p.tr("todos los tuyos")
		if !r.AllProjects {
			cuales = linea(strings.Join(r.Projects, ", "))
			if cuales == "" {
				cuales = p.tr("los elegidos, que este token no puede leer")
			}
		}
		p.di("A partir de las %02d:00 (%s). Proyectos: %s.", r.Hour, linea(r.Timezone), cuales)
	})
}
