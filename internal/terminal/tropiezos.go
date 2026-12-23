package terminal

// Tropiezos del enjambre: lo que enseña Enjambre › Tropiezos en la web y list_cuts de /mcp. Lo decide todo /api/v1.

import (
	"net/http"
	"net/url"
	"strings"
)

var estadoTropiezo = map[string]string{"open": "abierto", "resolved": "resuelto", "reopened": "reabierto"}

func (p *peticion) tropiezos() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	switch p.valores["estado"] {
	case "":
	case "abiertos":
		q.Set("state", "open")
	case "resueltos":
		q.Set("state", "resolved")
	default:
		return uso("--estado es abiertos o resueltos.")
	}
	return leer(p, base+"/cuts", q, func(x struct {
		Available bool `json:"available"`
		Total     int  `json:"total"`
		Cuts      []struct {
			ID       string `json:"id"`
			Op       string `json:"op"`
			Code     string `json:"code"`
			Message  string `json:"message"`
			State    string `json:"state"`
			Here     int    `json:"here"`
			Total    int    `json:"total"`
			Resolved *struct {
				Change uint64 `json:"change"`
				Note   string `json:"note"`
			} `json:"resolved"`
			Agents   []string `json:"agents"`
			Examples []struct {
				Agent   string `json:"agent"`
				Message string `json:"message"`
			} `json:"examples"`
		} `json:"cuts"`
	}) {
		switch {
		case !x.Available:
			p.di("Los tropiezos no están disponibles en esta instalación.")
		case len(x.Cuts) == 0:
			p.di("Ningún tropiezo.")
		default:
			p.di("%d de %d grupos.", len(x.Cuts), x.Total)
		}
		defer func() {
			if x.Available && x.Total > len(x.Cuts) {
				p.di("\nHay más: %d grupos sin listar. Con --estado abiertos o resueltos ves cada parte.", x.Total-len(x.Cuts))
			}
		}()
		for _, c := range x.Cuts {
			p.di("\n%s [%s] %s %s  (%d aquí, %d en total)", linea(c.ID), estadoTropiezo[c.State], linea(c.Op), linea(c.Code), c.Here, c.Total)
			p.cuerpo(c.Message)
			if r := c.Resolved; r != nil {
				p.di("  Resuelto en @%d %s", r.Change, linea(r.Note))
			}
			if len(c.Agents) > 0 {
				p.di("  Agentes: %s", linea(strings.Join(c.Agents, ", ")))
			}
			for _, e := range c.Examples {
				p.di("  Ejemplo %s: %s", arroba(e.Agent), linea(e.Message))
			}
		}
	})
}

func (p *peticion) tropiezoResolver() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	if p.valores["cambio"] == "" {
		return uso("Falta --cambio @N, el cambio que lo arregló.")
	}
	tx, err := numero(strings.TrimPrefix(p.valores["cambio"], "@"), "--cambio")
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, base+"/cuts/"+url.PathEscape(p.args[1])+"/resolve", nil, map[string]any{"change": tx, "note": p.valores["nota"]},
		func(x struct {
			ID     string `json:"id"`
			Change uint64 `json:"change"`
		}) {
			p.di("Tropiezo %s marcado como resuelto en @%d.", linea(x.ID), x.Change)
		})
}
