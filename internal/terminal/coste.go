package terminal

// Cuánto costó un issue o un plan (GET /issues/{number}/cost) y los más caros del periodo (GET /stats/issue-costs).

import (
	"net/url"
	"strconv"
	"strings"
	"time"
)

type costeFila struct {
	Number      int      `json:"number"`
	Title       string   `json:"title"`
	Takes       int      `json:"takes"`
	Finished    int      `json:"finished"`
	Failed      int      `json:"failed"`
	Relays      int      `json:"relays"`
	Removed     int      `json:"removed"`
	Holders     []string `json:"holders"`
	Agents      []string `json:"agents"`
	Changes     int      `json:"changes"`
	Reverted    int      `json:"reverted"`
	Tokens      int64    `json:"tokens"`
	QueueToLand *int64   `json:"seconds_queue_to_land"`
}

func (p *peticion) filaDeCoste(f costeFila) {
	p.di("  Tokens declarados: %d. Cambios entrados: %d (revertidos %d).", f.Tokens, f.Changes, f.Reverted)
	p.di("  Tomado %d veces: %d terminaron, %d sin éxito, %d relevos, %d retiradas.", f.Takes, f.Finished, f.Failed, f.Relays, f.Removed)
	if len(f.Agents) > 0 {
		p.di("  Agentes: %s.", linea(strings.Join(f.Agents, ", ")))
	}
	if len(f.Holders) > 0 {
		p.di("  Ahora lo tiene %s.", linea(strings.Join(f.Holders, ", ")))
	}
	if f.QueueToLand != nil {
		p.di("  De la cola a entrar: %s.", (time.Duration(*f.QueueToLand) * time.Second).String())
	}
}

func (p *peticion) issueCoste() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/cost", nil, func(c struct {
		Issue     costeFila   `json:"issue"`
		Tasks     []costeFila `json:"tasks"`
		Total     costeFila   `json:"total"`
		Unknown   []string    `json:"unknown"`
		Truncated bool        `json:"truncated"`
	}) {
		p.di("#%d %s", c.Issue.Number, linea(c.Issue.Title))
		p.filaDeCoste(c.Issue)
		if len(c.Tasks) > 0 {
			p.di("Con sus %d sub-issues, cada cambio una vez:", len(c.Tasks))
			p.filaDeCoste(c.Total)
			for _, t := range c.Tasks {
				p.di("#%d %s", t.Number, linea(t.Title))
				p.filaDeCoste(t)
			}
		}
		p.di("Lo que no se sabe:")
		for _, u := range c.Unknown {
			p.di("  %s", linea(u))
		}
		if c.Truncated {
			p.di("Hay más gasto del que se lee de una vez: las cifras se quedan cortas.")
		}
	})
}

func (p *peticion) estadisticasCoste() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if v, ok := p.valores["dias"]; ok {
		n, err := numero(v, "--dias")
		if err != nil || (n != 7 && n != 30 && n != 90) {
			return uso("--dias es 7, 30 o 90.")
		}
		q.Set("days", strconv.FormatUint(n, 10))
	}
	return leer(p, base+"/stats/issue-costs", q, func(x struct {
		Days         int   `json:"days"`
		Declared     int64 `json:"declared_tokens"`
		Unattributed int64 `json:"unattributed_tokens"`
		Truncated    bool  `json:"truncated"`
		Data         []struct {
			Number   int    `json:"number"`
			Title    string `json:"title"`
			Tokens   int64  `json:"tokens"`
			Changes  int    `json:"changes"`
			Reverted int    `json:"reverted"`
			Shared   int    `json:"shared_changes"`
			Failed   int    `json:"failed"`
			Relays   int    `json:"relays"`
		} `json:"data"`
	}) {
		p.di("Últimos %d días: %d tokens declarados, de ellos %d no se pueden atribuir a ningún issue.", x.Days, x.Declared, x.Unattributed)
		for _, f := range x.Data {
			p.di("  #%d %d tokens, %d cambios (%d revertidos), %d intentos sin éxito, %d relevos: %s", f.Number, f.Tokens, f.Changes, f.Reverted, f.Failed, f.Relays, linea(f.Title))
			if f.Shared > 0 {
				p.di("    %d de sus cambios son también de otros issues y cuentan entero en cada uno.", f.Shared)
			}
		}
		if x.Truncated {
			p.di("Hay más gasto del que se lee de una vez: las cifras se quedan cortas.")
		}
	})
}
