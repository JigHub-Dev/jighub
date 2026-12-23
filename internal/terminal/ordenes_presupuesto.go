package terminal

import "net/http"

// Presupuesto de tokens (docs/diseno/PRESUPUESTO-DE-TOKENS.md): solo se lee; lo pone y lo levanta una persona en la web.

func ordenesPresupuesto() []orden {
	return []orden{
		{ruta: "gasto presupuesto", args: "<org/proyecto>", n: 1, hacer: (*peticion).gastoPresupuesto,
			ayuda: "Cuántos tokens quedan antes del freno, lo gastado de cada presupuesto y, si hay un freno, por qué y quién lo levanta.\nLas cifras son de los miembros del proyecto."},
	}
}

func (p *peticion) gastoPresupuesto() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, ruta+"/token-budget", nil, nil, func(x struct {
		Stopped   bool   `json:"stopped"`
		Reason    string `json:"reason"`
		Remaining *int64 `json:"remaining"`
		Data      []struct {
			Scope   string `json:"scope"`
			Agent   string `json:"agent"`
			Period  string `json:"period"`
			End     string `json:"period_end"`
			Limit   int64  `json:"limit"`
			Used    int64  `json:"used"`
			Stopped bool   `json:"stopped"`
		} `json:"data"`
	}) {
		for _, b := range x.Data {
			quien := "todo el proyecto"
			if b.Agent != "" {
				quien = "agente " + linea(b.Agent)
			}
			estado := ""
			if b.Stopped {
				estado = "  FRENADO"
			}
			p.di("%s  %d de %d  (%s, hasta antes del %s)%s", quien, b.Used, b.Limit, linea(b.Period), linea(b.End), estado)
		}
		switch {
		case x.Stopped:
			p.di("%s", linea(x.Reason))
		case x.Remaining != nil:
			p.di("Te quedan %d tokens antes del freno.", *x.Remaining)
		case len(x.Data) == 0:
			p.di("No hay presupuestos que puedas ver en este proyecto.")
		}
	})
}
