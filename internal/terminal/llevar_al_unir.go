package terminal

// «jh propuesta llevar» (docs/diseno/LLEVAR-AL-UNIR.md): a qué troncos de versión llega una propuesta.

import (
	"net/http"
	"net/url"
	"strings"
)

type troncosPropuesta struct {
	Proposal int    `json:"proposal"`
	MergedTx uint64 `json:"merged_tx"`
	InTrunks []struct {
		Trunk string `json:"trunk"`
		As    uint64 `json:"as"`
	} `json:"in_trunks"`
	Requests []struct {
		Trunk  string `json:"trunk"`
		State  string `json:"state"`
		As     uint64 `json:"as"`
		Reason string `json:"reason"`
	} `json:"requests"`
	Available []string `json:"available"`
}

func (p *peticion) propuestaLlevar() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	ruta += "/backports"
	var trunks []string
	for _, t := range strings.Split(p.valores["a"], ",") {
		if t = strings.TrimSpace(t); t != "" {
			trunks = append(trunks, t)
		}
	}
	quitar := strings.TrimSpace(p.valores["cancelar"])
	switch {
	case len(trunks) > 0 && quitar != "":
		return uso("usa --a o --cancelar, no los dos a la vez.")
	case len(trunks) > 0:
		return hecho(p, http.MethodPost, ruta, nil, map[string]any{"trunks": trunks}, p.diTroncos)
	case quitar != "":
		return hecho(p, http.MethodDelete, ruta, url.Values{"trunk": {quitar}}, nil, p.diTroncos)
	}
	return leer(p, ruta, nil, p.diTroncos)
}

func (p *peticion) diTroncos(x troncosPropuesta) {
	if x.MergedTx > 0 {
		p.di("Propuesta #%d: entró como @%d.", x.Proposal, x.MergedTx)
	} else {
		p.di("Propuesta #%d: todavía no ha entrado.", x.Proposal)
	}
	for _, t := range x.InTrunks {
		if t.As > 0 {
			p.di("  ya está en %s como @%d", linea(t.Trunk), t.As)
		} else {
			p.di("  ya está en %s", linea(t.Trunk))
		}
	}
	for _, r := range x.Requests {
		dicho := p.tr("se llevará al unirse")
		switch {
		case r.State == "done" && r.As > 0:
			p.di("  %s: entró como @%d", linea(r.Trunk), r.As)
			continue
		case r.State == "done":
			dicho = p.tr("ya tenía ese contenido")
		case r.State == "held":
			dicho = p.tr("espera la aprobación de una zona protegida")
		case r.State == "failed":
			dicho = p.tr("no entró: ") + linea(r.Reason)
		case r.Reason != "":
			dicho = p.tr("en espera, se vuelve a probar solo: ") + linea(r.Reason)
		case x.MergedTx > 0:
			dicho = p.tr("llevándose")
		}
		p.di("  %s: %s", linea(r.Trunk), dicho)
	}
	if len(x.Available) > 0 {
		p.di("Se puede pedir: %s", linea(strings.Join(x.Available, ", ")))
	}
}
