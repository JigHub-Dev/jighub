package terminal

// «reemplazar»: buscar y reemplazar un texto en todo un proyecto (internal/api/reemplazar.go decide quién puede y por dónde
// entra). Sin --aplicar solo enseña qué cambiaría.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const ayudaReemplazar = "Busca un texto tal cual (con --comodines, «*» es cualquier texto de la línea; con --regex, una expresión regular; en los dos\n<nuevo> admite $1…$9) en el proyecto y enseña qué cambiaría, con el @N. Para escribirlo, repite con\n--aplicar --base @N: entra como un solo cambio, o queda como propuesta si no puedes entrar (o con --proponer). Si algo de lo que\ncambia se movió después de @N, no se escribe nada. --rutas y --excluir admiten src/**, *.go o docs/. Con <nuevo> vacío (\"\"), quita.\nEn varios proyectos de una organización: jh reemplazar varios.\nEjemplo: jh reemplazar acme/api NewClient Connect --palabra --rutas internal/\n         jh reemplazar acme/api NewClient Connect --palabra --rutas internal/ --aplicar --base @120"

var ordenReemplazar = orden{ruta: "reemplazar", args: "<org/proyecto> <buscar> <nuevo>",
	opts: "[--rutas A,B] [--excluir C] [--archivos R,S] [--comodines] [--regex] [--sin-mayusculas] [--palabra] [--diff] [--aplicar --base @N] [--proponer] [--motivo T] [--permitir-secretos RUTA,...]",
	n:    3, valores: []string{"rutas", "excluir", "archivos", "base", "motivo", "permitir-secretos"},
	marcas: []string{"comodines", "regex", "sin-mayusculas", "palabra", "diff", "aplicar", "proponer"}, hacer: (*peticion).reemplazar, ayuda: ayudaReemplazar}

func (p *peticion) reemplazar() error {
	base, err := p.proyecto(0)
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
	var tx uint64
	if v := p.valores["base"]; v != "" {
		if tx, err = numero(strings.TrimPrefix(v, "@"), "--base"); err != nil {
			return err
		}
	}
	if p.marcas["aplicar"] {
		return p.reemplazarAplicar(base, buscar, nuevo, tx)
	}
	q := url.Values{"find": {buscar}, "with": {nuevo}}
	if m := p.modoDeReemplazo(); m != "" {
		q.Set("mode", m)
	}
	if p.marcas["sin-mayusculas"] {
		q.Set("ignore_case", "true")
	}
	if p.marcas["palabra"] {
		q.Set("word", "true")
	}
	if p.marcas["proponer"] {
		q.Set("propose", "true")
	}
	if tx > 0 {
		q.Set("base_tx", strconv.FormatUint(tx, 10))
	}
	q["path"], q["exclude"], q["file"] = comas(p.valores["rutas"]), comas(p.valores["excluir"]), comas(p.valores["archivos"])
	return leer(p, base+"/replace", q, func(x struct {
		BaseTx  uint64 `json:"base_tx"`
		Matches int    `json:"matches"`
		Files   []struct {
			Path    string `json:"path"`
			Matches int    `json:"matches"`
			Diff    string `json:"diff"`
			Secret  string `json:"secret"`
		} `json:"files"`
		Skipped []struct {
			Path string `json:"path"`
			Why  string `json:"why"`
		} `json:"skipped"`
		MoreSkipped int    `json:"more_skipped"`
		Incomplete  string `json:"incomplete"`
		AsProposal  bool   `json:"as_proposal"`
	}) {
		p.di("No se escribió nada. En @%d cambiarían %d coincidencias en %d archivos.", x.BaseTx, x.Matches, len(x.Files))
		for _, f := range x.Files {
			p.di("  %s (%d)", linea(f.Path), f.Matches)
			if f.Secret != "" {
				p.di("    parece guardar un secreto (%s): pide --permitir-secretos", linea(f.Secret))
			}
			if p.marcas["diff"] {
				for _, l := range strings.Split(strings.TrimRight(f.Diff, "\n"), "\n") {
					p.di("    %s", linea(l))
				}
			}
		}
		for _, s := range x.Skipped {
			p.di("No cambia %s: %s", linea(s.Path), linea(s.Why))
		}
		if x.MoreSkipped > 0 {
			p.di("Y %d más que tampoco se cambian.", x.MoreSkipped)
		}
		switch {
		case x.Incomplete != "":
			p.di("Incompleto, así no se puede aplicar: %s", linea(x.Incomplete))
		case len(x.Files) > 0:
			como := p.tr("Para escribirlo")
			if x.AsProposal {
				como = p.tr("Para dejarlo como propuesta")
			}
			p.di("%s, repite con --aplicar --base @%d.", como, x.BaseTx)
		}
	})
}

func (p *peticion) reemplazarAplicar(base, buscar, nuevo string, tx uint64) error {
	if tx == 0 {
		return uso("Falta --base: el @N que dio la vista previa (la misma orden sin --aplicar).")
	}
	in := p.conMotivo(map[string]any{"base_tx": tx, "find": buscar, "with": nuevo})
	if m := p.modoDeReemplazo(); m != "" {
		in["mode"] = m
	}
	if p.marcas["sin-mayusculas"] {
		in["ignore_case"] = true
	}
	if p.marcas["palabra"] {
		in["word"] = true
	}
	if p.marcas["proponer"] {
		in["propose"] = true
	}
	for campo, opcion := range map[string]string{"paths": "rutas", "exclude": "excluir", "files": "archivos", "allow_secrets": "permitir-secretos"} {
		if v := comas(p.valores[opcion]); len(v) > 0 {
			in[campo] = v
		}
	}
	return conDetalle(hecho(p, http.MethodPost, base+"/replace", nil, in, func(x struct {
		Tx       uint64 `json:"tx"`
		Files    int    `json:"files"`
		Proposal int    `json:"proposal"`
		Pending  bool   `json:"pending_approval"`
		Approval string `json:"approval"`
		Next     string `json:"next"`
		URL      string `json:"url"`
		alEscribir
	}) {
		switch {
		case x.Proposal > 0:
			p.di("No entró al tronco: quedó como propuesta #%d (%d archivos).", x.Proposal, x.Files)
			p.sigueLaPropuesta(x.Proposal)
		case x.Pending:
			p.di("No entró todavía: espera la aprobación %s.", linea(x.Approval))
			if x.Next != "" {
				p.di("%s", linea(x.Next))
			}
		default:
			p.di("Reemplazado en @%d (%d archivos).", x.Tx, x.Files)
			if x.URL != "" {
				p.di("%s", linea(x.URL))
			}
		}
		p.avisosAlEscribir(x.alEscribir)
	}))
}

// modoDeReemplazo es el mode de la API que dicen --comodines y --regex.
func (p *peticion) modoDeReemplazo() string {
	switch {
	case p.marcas["comodines"]:
		return "wildcard"
	case p.marcas["regex"]:
		return "regex"
	}
	return ""
}
