package terminal

// Lo que observas y las conversaciones a las que estás suscrito. Destacar, observar y seguir están en seguir_cuentas.go.

import (
	"time"

	"jighub/internal/enclaro"
)

func ordenesSuscripciones() []orden {
	return []orden{
		{ruta: "observados", opts: "[--nivel todo|excepciones|silencio] " + optPagina, valores: append([]string{"nivel"}, paginadas...), hacer: (*peticion).observados,
			ayuda: "Los proyectos que observas y con qué nivel de avisos."},
		{ruta: "suscripciones", opts: "[--proyecto org/proyecto] [--estado subscribed|muted] [--razon manual|author|comment|assigned|mention] " + optPagina,
			valores: append([]string{"proyecto", "estado", "razon"}, paginadas...), hacer: (*peticion).suscripciones,
			ayuda: "Los issues, propuestas y discusiones de los que te llegan avisos (o que silenciaste), y por qué."},
	}
}

func (p *peticion) observados() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	vacio := p.tr("No observas ningún proyecto.")
	if v, ok := p.valores["nivel"]; ok {
		if v != "todo" && v != "excepciones" && v != "silencio" {
			return uso("--nivel es todo, excepciones o silencio.")
		}
		q.Set("level", v)
		vacio = p.tr("No observas ningún proyecto con el nivel ") + v + "."
	}
	return lista(p, "/api/v1/user/subscriptions/projects", q, vacio, func(x struct {
		Project string `json:"project"`
		Level   string `json:"level"`
	}) {
		p.di("%s", partes(linea(x.Project), linea(x.Level)))
	})
}

func (p *peticion) suscripciones() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	vacio := p.tr("No estás suscrito a nada.")
	for opcion, campo := range map[string]string{"proyecto": "project", "estado": "state", "razon": "reason"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(campo, v)
			vacio = p.tr("Ninguna suscripción cumple eso.")
		}
	}
	return lista(p, "/api/v1/user/subscriptions", q, vacio, func(x struct {
		Project   string    `json:"project"`
		Kind      string    `json:"kind"`
		Number    string    `json:"number"`
		Title     string    `json:"title"`
		State     string    `json:"state"`
		Reason    string    `json:"reason"`
		UpdatedAt time.Time `json:"updated_at"`
	}) {
		tipo := linea(x.Kind)
		switch x.Kind {
		case "proposal":
			tipo = "propuesta"
		case "discussion":
			tipo = p.tr("discusión")
		}
		estado := p.enClaro(x.State)
		if x.Kind != "issue" {
			estado = p.enClaraF(x.State)
		}
		p.di("%s", partes(linea(x.Project), tipo+" "+linea(x.Number), estado, razonDeSuscripcion(x.Reason), fecha(x.UpdatedAt), linea(x.Title)))
	})
}

// razonDeSuscripcion dice por qué está en la lista.
func razonDeSuscripcion(codigo string) string { return linea(enclaro.RazonDeSuscripcion(codigo)) }
