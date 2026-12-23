package terminal

// «reemplazar varios»: el mismo reemplazo en varios proyectos de una organización, una propuesta por proyecto, y «reemplazar
// lotes» para ver en qué quedaron (internal/api/reemplazar_lote.go).

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	ayudaReemplazarVarios = "El reemplazo de «reemplazar» en hasta 20 proyectos de la organización en los que puedes escribir: una propuesta por proyecto, nunca directo\nal tronco. Sin --aplicar enseña cuánto cambiaría en cada uno y su @N. Con --aplicar, cada proyecto va como nombre@N. Si algo queda\npendiente, repite con la --clave que dice.\nEjemplo: jh reemplazar varios acme NewClient Connect --proyectos api,web\n         jh reemplazar varios acme NewClient Connect --proyectos api@120,web@88 --aplicar"
	ayudaReemplazarLotes  = "Los reemplazos en varios proyectos de la organización: cuántas propuestas siguen abiertas, entraron o se cerraron.\nEjemplo: jh reemplazar lotes acme"
	ayudaReemplazarLote   = "Cada proyecto de un lote con su propuesta y en qué está.\nEjemplo: jh reemplazar lote acme 5b0c1c9e-0000-0000-0000-000000000000"
)

var ordenesReemplazarLote = []orden{
	{ruta: "reemplazar varios", args: "<org> <buscar> <nuevo>", opts: "--proyectos A,B [--aplicar] [--comodines] [--regex] [--sin-mayusculas] [--palabra] [--rutas A,B] [--excluir C] [--motivo T] [--clave K]", n: 3,
		valores: []string{"proyectos", "rutas", "excluir", "motivo", "clave"}, marcas: []string{"aplicar", "comodines", "regex", "sin-mayusculas", "palabra"}, hacer: (*peticion).reemplazarVarios, ayuda: ayudaReemplazarVarios},
	{ruta: "reemplazar lotes", args: "<org>", n: 1, hacer: (*peticion).reemplazarLotes, ayuda: ayudaReemplazarLotes},
	{ruta: "reemplazar lote", args: "<org> <lote>", n: 2, hacer: (*peticion).reemplazarLote, ayuda: ayudaReemplazarLote},
}

type loteProyecto struct {
	Project       string `json:"project"`
	State         string `json:"state"`
	BaseTx        uint64 `json:"base_tx"`
	Files         int    `json:"files"`
	Matches       int    `json:"matches"`
	Proposal      int    `json:"proposal"`
	ProposalState string `json:"proposal_state"`
	URL           string `json:"url"`
	Detail        string `json:"detail"`
}

func (p *peticion) pintaLote(items []loteProyecto) {
	for _, x := range items {
		texto := linea(x.Project) + ": " + linea(x.State)
		if x.Proposal > 0 {
			texto += ", propuesta #" + strconv.Itoa(x.Proposal) + " " + linea(x.ProposalState)
		}
		if x.Detail != "" {
			texto += " (" + linea(x.Detail) + ")"
		}
		p.di("%s", texto)
	}
}

func (p *peticion) reemplazarVarios() error {
	ruta, err := p.rutaOrg("/replace")
	if err != nil {
		return err
	}
	buscar, nuevo := p.args[1], p.args[2]
	if buscar == "" {
		return uso("Falta qué buscar.")
	}
	if p.marcas["comodines"] && p.marcas["regex"] {
		return uso("Van --comodines o --regex, no los dos.")
	}
	proyectos := comas(p.valores["proyectos"])
	if len(proyectos) == 0 {
		return uso("Falta --proyectos, separados por comas.")
	}
	if !p.marcas["aplicar"] {
		q := url.Values{"find": {buscar}, "with": {nuevo}, "project": proyectos, "path": comas(p.valores["rutas"]), "exclude": comas(p.valores["excluir"])}
		if m := p.modoDeReemplazo(); m != "" {
			q.Set("mode", m)
		}
		if p.marcas["sin-mayusculas"] {
			q.Set("ignore_case", "true")
		}
		if p.marcas["palabra"] {
			q.Set("word", "true")
		}
		return leer(p, ruta, q, func(x struct {
			Results []loteProyecto `json:"results"`
		}) {
			p.di("No se escribió nada.")
			var aplicar []string
			for _, r := range x.Results {
				if r.BaseTx == 0 {
					p.di("%s: %s", linea(r.Project), linea(r.Detail))
					continue
				}
				p.di("%s @%d: %d coincidencias en %d archivos %s", linea(r.Project), r.BaseTx, r.Matches, r.Files, linea(r.Detail))
				if r.Matches > 0 && r.State == "" {
					aplicar = append(aplicar, linea(r.Project)+"@"+strconv.FormatUint(r.BaseTx, 10))
				}
			}
			if len(aplicar) > 0 {
				p.di("Para abrir las propuestas, repite con --aplicar --proyectos %s", strings.Join(aplicar, ","))
			}
		})
	}
	var destinos []map[string]any
	for _, x := range proyectos {
		nombre, en, ok := strings.Cut(x, "@")
		tx, err := strconv.ParseUint(en, 10, 64)
		if !ok || err != nil || tx == 0 {
			return uso("Con --aplicar cada proyecto va con el @N de la vista previa: nombre@N.")
		}
		destinos = append(destinos, map[string]any{"project": nombre, "base_tx": tx})
	}
	in := p.conMotivo(map[string]any{"find": buscar, "with": nuevo, "projects": destinos})
	if m := p.modoDeReemplazo(); m != "" {
		in["mode"] = m
	}
	if p.marcas["sin-mayusculas"] {
		in["ignore_case"] = true
	}
	if p.marcas["palabra"] {
		in["word"] = true
	}
	for campo, opcion := range map[string]string{"paths": "rutas", "exclude": "excluir"} {
		if v := comas(p.valores[opcion]); len(v) > 0 {
			in[campo] = v
		}
	}
	if k := p.valores["clave"]; k != "" {
		in["key"] = k
	}
	return conDetalle(hecho(p, http.MethodPost, ruta, nil, in, func(x struct {
		Batch   string         `json:"batch"`
		Key     string         `json:"key"`
		Pending int            `json:"pending"`
		Results []loteProyecto `json:"results"`
	}) {
		p.di("Lote %s.", linea(x.Batch))
		p.pintaLote(x.Results)
		if x.Pending > 0 {
			p.di("Quedan %d pendientes: repite la misma orden con --clave %s.", x.Pending, linea(x.Key))
		}
	}))
}

func (p *peticion) reemplazarLotes() error {
	ruta, err := p.rutaOrg("/replacements")
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(x struct {
		Batches []struct {
			Batch   string `json:"batch"`
			Title   string `json:"title"`
			Open    int    `json:"open"`
			Merged  int    `json:"merged"`
			Closed  int    `json:"closed"`
			Pending int    `json:"pending"`
			Failed  int    `json:"failed"`
		} `json:"batches"`
	}) {
		if len(x.Batches) == 0 {
			p.di("No hay lotes de reemplazo que puedas ver.")
		}
		for _, b := range x.Batches {
			p.di("%s  %s: %d abiertas, %d unidas, %d cerradas, %d pendientes, %d fallidas", linea(b.Batch), linea(b.Title), b.Open, b.Merged, b.Closed, b.Pending, b.Failed)
		}
	})
}

func (p *peticion) reemplazarLote() error {
	ruta, err := p.rutaOrg("/replacements/" + url.PathEscape(p.args[1]))
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(x struct {
		Title   string         `json:"title"`
		Results []loteProyecto `json:"results"`
	}) {
		p.di("%s", linea(x.Title))
		p.pintaLote(x.Results)
	})
}
