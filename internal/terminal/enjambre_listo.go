package terminal

// «jh enjambre listo»: ¿está todo listo para que el enjambre trabaje esta noche? (GET …/swarm/ready).

import (
	"net/url"
	"time"
)

type listoJSON struct {
	Ready   bool      `json:"ready"`
	Summary string    `json:"summary"`
	Until   time.Time `json:"until"`
	Items   []struct {
		Level string `json:"level"`
		Title string `json:"title"`
		Fix   string `json:"fix"`
		URL   string `json:"url"`
	} `json:"items"`
	AgentsSkipped bool     `json:"agents_skipped"`
	Incomplete    []string `json:"incomplete"`
}

func (p *peticion) enjambreListo() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if v := p.valores["horas"]; v != "" {
		q.Set("hours", v)
	}
	return leer(p, base+"/swarm/ready", q, func(x listoJSON) {
		p.di("%s (hasta el %s)", linea(x.Summary), fecha(x.Until))
		for _, i := range x.Items {
			marca := "Mirar"
			if i.Level == "para" {
				marca = p.tr("LO PARA")
			}
			p.di("\n%s: %s", marca, linea(i.Title))
			p.di("    %s", linea(i.Fix))
			if i.URL != "" {
				p.di("    %s", linea(i.URL))
			}
		}
		for _, f := range x.Incomplete {
			p.di("\nNo se pudo leer: %s", linea(f))
		}
		if x.AgentsSkipped {
			p.di("\nLos agentes no se han mirado: eso lo ve la persona que responde por ellos.")
		}
	})
}
