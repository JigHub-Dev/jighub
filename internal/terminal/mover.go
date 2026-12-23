package terminal

import (
	"net/http"
	"strings"
)

func (p *peticion) archivoMover() error { return p.moverOEliminar(p.args[2], false) }

func (p *peticion) archivoDuplicar() error { return p.moverOEliminar(p.args[2], false) }

func (p *peticion) archivoEliminar() error { return p.moverOEliminar("", true) }

func (p *peticion) archivoEjecutable() error { return p.moverOEliminar("", false) }

// moverOEliminar mueve (o duplica, en «archivo duplicar») un archivo o una carpeta a destino, los elimina o, en «archivo
// ejecutable», cambia el permiso de un archivo (internal/api/mover.go decide quién puede y por dónde
// entra). No viaja el contenido.
func (p *peticion) moverOEliminar(destino string, eliminar bool) error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	in := p.conMotivo(map[string]any{"path": p.args[1]})
	permiso, ejecutable := p.orden == "archivo ejecutable", !p.marcas["quitar"]
	switch {
	case permiso:
		in["executable"] = ejecutable
	case eliminar:
		in["delete"] = true
	case strings.TrimSpace(destino) == "":
		return uso("Falta la ruta nueva.")
	default:
		in["to"] = destino
	}
	copia := p.orden == "archivo duplicar"
	if copia {
		in["copy"] = true
	}
	if v := p.valores["visto"]; v != "" {
		visto, err := numero(strings.TrimPrefix(v, "@"), "--visto")
		if err != nil {
			return err
		}
		in["base_tx"] = visto
	}
	if p.marcas["borrado-masivo"] {
		in["allow_mass_delete"] = true
	}
	if v := comas(p.valores["reemplazar"]); len(v) > 0 {
		in["replace"] = v
	}
	if p.marcas["ver"] {
		in["dry_run"] = true
	}
	datos, err := p.api(http.MethodPost, base+"/move", nil, in)
	if err != nil {
		return conDetalle(err)
	}
	return pintarRespuesta(p, datos, func(x struct {
		BaseTx   uint64 `json:"base_tx"`
		Tx       uint64 `json:"tx"`
		Proposal int    `json:"proposal"`
		Pending  bool   `json:"pending_approval"`
		Approval string `json:"approval"`
		Next     string `json:"next"`
		DryRun   bool   `json:"dry_run"`
		Changes  []struct {
			Path string `json:"path"`
			To   string `json:"to"`
		} `json:"changes"`
		alEscribir
	}) {
		switch {
		case x.DryRun:
			p.di("No se escribió nada. Sobre @%d tocaría:", x.BaseTx)
			for _, c := range x.Changes {
				switch {
				case permiso && ejecutable:
					p.di("  hace ejecutable %s", linea(c.Path))
				case permiso:
					p.di("  quita el permiso de ejecución a %s", linea(c.Path))
				case c.To == "":
					p.di("  elimina %s", linea(c.Path))
				case copia:
					p.di("  copia %s en %s", linea(c.Path), linea(c.To))
				default:
					p.di("  mueve %s a %s", linea(c.Path), linea(c.To))
				}
			}
		case x.Proposal > 0:
			p.di("No entró al tronco: quedó como propuesta #%d.", x.Proposal)
			p.sigueLaPropuesta(x.Proposal)
		case x.Pending:
			p.di("No entró todavía: espera la aprobación %s.", linea(x.Approval))
			if x.Next != "" {
				p.di("%s", linea(x.Next))
			}
		default:
			p.di("Entró @%d.", x.Tx)
			if !permiso && !copia { // lo que se movió o se borró deja enlaces atrás
				p.di("Documentación que lo nombraba: «revisar-enlaces» (enlaces rotos de los .md) y «docs-atrasadas» (wiki y .md).")
			}
		}
		p.avisosAlEscribir(x.alEscribir)
	})
}
