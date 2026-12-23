package terminal

// «jh consumo»: cuánto llevo de cada tope, cuánto me queda y cuándo se libera (GET …/consumption).

import (
	"net/url"
	"time"
)

func ordenesConsumo() []orden {
	return []orden{
		{ruta: "consumo", args: "[org/proyecto]", mas: 1, hacer: (*peticion).consumo,
			ayuda: "Cuánto llevas de cada tope de tu cuenta, cuánto te queda y cuándo se libera; con un proyecto, los que te tocan en él.\nUn agente gasta de la cuenta de quien responde por él. Preguntar solo gasta una petición."},
		{ruta: "organizacion consumo", args: "<organización>", n: 1, hacer: (*peticion).organizacionConsumo,
			ayuda: "Cuánto llevan de sus topes la organización y sus agentes. Solo para quienes la dirigen."},
	}
}

type consumoJSON struct {
	Label     string     `json:"label"`
	Limit     int64      `json:"limit"`
	Used      int64      `json:"used"`
	Remaining int64      `json:"remaining"`
	Unit      string     `json:"unit"`
	FreesAt   *time.Time `json:"frees_at"`
	Frees     string     `json:"frees"`
}

type consumosJSON struct {
	CountsAgainst string        `json:"counts_against"`
	Partial       bool          `json:"partial"`
	Data          []consumoJSON `json:"data"`
}

func (c consumoJSON) String() string {
	n := func(v int64) string {
		if c.Unit == "bytes" {
			return enDisco(v)
		}
		return n10(uint64(max(v, 0)))
	}
	s := linea(c.Label) + ": "
	switch {
	case c.Limit <= 0:
		s += n(c.Used) + " (sin tope)"
	case c.Used >= c.Limit:
		s += n(c.Used) + " de " + n(c.Limit) + ", no queda"
	default:
		s += n(c.Used) + " de " + n(c.Limit) + ", quedan " + n(c.Remaining)
	}
	switch {
	case c.FreesAt != nil && c.Limit > 0 && c.Used >= c.Limit:
		s += "; vuelve a haber sitio " + fecha(*c.FreesAt)
	case c.FreesAt != nil:
		s += "; lo primero se libera " + fecha(*c.FreesAt)
	case c.Frees != "" && c.Limit > 0 && c.Used >= c.Limit:
		s += ". " + linea(c.Frees)
	}
	return s
}

func (p *peticion) pintarConsumo(x consumosJSON) {
	switch x.CountsAgainst {
	case "your_responsible":
		p.di("Cuenta contra la cuenta de quien responde por ti: lo comparten sus tokens y sus agentes.")
	case "organization":
		p.di("Cuenta contra la organización responsable: lo comparten sus agentes.")
	}
	if len(x.Data) == 0 {
		p.di("No hay ningún tope que te toque aquí.")
	}
	for _, c := range x.Data {
		p.di("%s", c)
	}
	if x.Partial {
		p.di("Faltan los topes de la cuenta (agentes, invitaciones, espacio): piden un token con user.read y sin acotar.")
	}
}

func (p *peticion) consumo() error {
	ruta := "/api/v1/user/consumption"
	if len(p.args) > 0 {
		base, err := p.proyecto(0)
		if err != nil {
			return err
		}
		ruta = base + "/consumption"
	}
	return leer(p, ruta, nil, p.pintarConsumo)
}

func (p *peticion) organizacionConsumo() error {
	return leer(p, "/api/v1/orgs/"+url.PathEscape(p.args[0])+"/consumption", nil, p.pintarConsumo)
}
