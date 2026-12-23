package terminal

import (
	"net/http"
	"strings"
)

// restaurar deja un archivo o una carpeta como estaba en un @N, o en tronco@N (internal/api/restaurar.go decide quién puede y
// por dónde entra).
func (p *peticion) restaurar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	tronco, n := "", p.args[2]
	if i := strings.LastIndex(n, "@"); i > 0 {
		tronco, n = n[:i], n[i:]
	}
	tx, err := numero(strings.TrimPrefix(n, "@"), "El @N")
	if err != nil {
		return err
	}
	in := p.conMotivo(map[string]any{"path": p.args[1], "tx": tx})
	if tronco != "" {
		in["trunk"] = tronco
	}
	if v := p.valores["visto"]; v != "" {
		visto, err := numero(strings.TrimPrefix(v, "@"), "--visto")
		if err != nil {
			return err
		}
		in["base_tx"] = visto
	}
	if p.marcas["con-secretos"] {
		in["allow_secrets"] = []string{p.args[1]}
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
	return conDetalle(hecho(p, http.MethodPost, base+"/restore", nil, in, func(x struct {
		BaseTx   uint64 `json:"base_tx"`
		Tx       uint64 `json:"tx"`
		Proposal int    `json:"proposal"`
		Pending  bool   `json:"pending_approval"`
		Approval string `json:"approval"`
		Next     string `json:"next"`
		URL      string `json:"url"`
		DryRun   bool   `json:"dry_run"`
		Changes  []struct {
			Path   string `json:"path"`
			Action string `json:"action"`
			Moved  string `json:"moved"`
		} `json:"changes"`
		alEscribir
	}) {
		switch {
		case x.DryRun:
			p.di("No se escribió nada. Sobre @%d cambiaría:", x.BaseTx)
			verbos := map[string]string{"change": "cambia", "recreate": "vuelve", "delete": "borra"}
			for _, c := range x.Changes {
				if c.Moved != "" {
					p.di("  %s %s (movido: %s)", verbos[c.Action], linea(c.Path), linea(c.Moved))
				} else {
					p.di("  %s %s", verbos[c.Action], linea(c.Path))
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
			p.di("Restaurado en @%d.", x.Tx)
			if x.URL != "" {
				p.di("%s", linea(x.URL))
			}
		}
		p.avisosAlEscribir(x.alEscribir)
	}))
}
