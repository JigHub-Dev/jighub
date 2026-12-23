package terminal

// Revertir uno o varios @N de principal (o, con --tronco, de un tronco de versión): POST …/reverts, con sus permisos, zonas y topes (lo mismo que la web y revert_changes de
// /mcp). Sin --confirmar solo dice qué pasaría; confirmar pide el --visto de ese ensayo, para no revertir a ciegas.

import (
	"net/http"
	"strings"
)

var estadoReversion = map[string]string{
	"revert": "se revertiría", "already": "ya estaba revertido", "cancels": "se anula con otro del lote", "pending": "esperando aprobación",
	"refused": "no se puede revertir", "reverted": "revertido", "failed": "NO entró", "waiting": "sin intentar: depende de uno por aprobar",
	"not_tried": "sin intentar",
}

type pasoReversion struct {
	Tx       uint64 `json:"tx"`
	State    string `json:"state"`
	Motive   string `json:"motive"`
	NewTx    uint64 `json:"new_tx"`
	Approval string `json:"approval"`
	Files    []struct {
		Path string `json:"path"`
	} `json:"files"`
	Later []struct {
		Tx     uint64   `json:"tx"`
		Motive string   `json:"motive"`
		Paths  []string `json:"paths"`
	} `json:"later"`
	Conflicts []struct {
		Path string `json:"path"`
		Why  string `json:"why"`
	} `json:"conflicts"`
	Unknown  []string `json:"unknown"`
	Zones    []string `json:"zones"`
	Next     string   `json:"next"`
	WaitsFor uint64   `json:"waits_for"`
	By       uint64   `json:"by"`
	Reason   string   `json:"reason"`
}

func (p *peticion) pintaPaso(c pasoReversion) {
	estado := estadoReversion[c.State]
	switch {
	case c.State == "revert" && len(c.Conflicts) > 0:
		estado = "CHOCA"
	case c.State == "revert" && c.WaitsFor != 0:
		estado = "esperaría a @" + n10(c.WaitsFor)
	}
	p.di("@%d [%s] %s", c.Tx, estado, linea(c.Motive))
	if c.NewTx != 0 {
		p.di("  entró como @%d", c.NewTx)
	}
	if c.By != 0 {
		p.di("  por o junto a @%d", c.By)
	}
	if c.Approval != "" {
		p.di("  aprobación %s", linea(c.Approval))
	}
	if c.Next != "" {
		p.di("  %s", linea(c.Next))
	}
	if c.Reason != "" {
		p.di("  %s", linea(c.Reason))
	}
	if len(c.Files) > 0 {
		rutas := make([]string, len(c.Files))
		for i, f := range c.Files {
			rutas[i] = f.Path
		}
		p.di("  archivos: %s", linea(strings.Join(rutas, ", ")))
	}
	for _, x := range c.Conflicts {
		p.di("  choca en %s: %s", linea(x.Path), linea(x.Why))
	}
	if len(c.Unknown) > 0 {
		p.di("  no se sabe si chocará (hasta revertir los de encima): %s", linea(strings.Join(c.Unknown, ", ")))
	}
	if len(c.Zones) > 0 {
		p.di("  zona protegida: %s", linea(strings.Join(c.Zones, ", ")))
	}
	if c.State == "revert" {
		for _, l := range c.Later {
			p.di("  posterior sin elegir: @%d %s (%s)", l.Tx, linea(l.Motive), linea(strings.Join(l.Paths, ", ")))
		}
	}
}

func (p *peticion) revertir() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	confirmar, motivo, visto := p.marcas["confirmar"], strings.TrimSpace(p.valores["motivo"]), strings.TrimSpace(p.valores["visto"])
	if confirmar && (motivo == "" || visto == "") {
		return uso("Con --confirmar van --motivo y --visto: corre antes la orden sin --confirmar y lee qué pasaría.")
	}
	if !confirmar && (motivo != "" || visto != "") {
		return uso("--motivo y --visto solo valen con --confirmar.")
	}
	cuerpo := map[string]any{"changes": p.args[1], "dry_run": !confirmar}
	if confirmar {
		cuerpo["motive"], cuerpo["seen"] = motivo, visto
	}
	enTronco := ""
	if t := strings.TrimSpace(p.valores["tronco"]); t != "" {
		cuerpo["trunk"], enTronco = t, "--tronco "+linea(t)+" "
	}
	return hecho(p, http.MethodPost, base+"/reverts", nil, cuerpo, func(x struct {
		Changes     []pasoReversion `json:"changes"`
		Blocker     string          `json:"blocker"`
		Seen        string          `json:"seen"`
		Reverted    int             `json:"reverted"`
		Pending     int             `json:"pending"`
		NotReverted int             `json:"not_reverted"`
	}) {
		if confirmar {
			p.di("Revertidos: %d. Esperando aprobación: %d. Sin revertir: %d.", x.Reverted, x.Pending, x.NotReverted)
		} else {
			p.di("Vista previa, no se escribió nada. Se revierten uno a uno, del más nuevo al más viejo.")
		}
		for _, c := range x.Changes {
			p.pintaPaso(c)
		}
		switch {
		case confirmar && x.NotReverted > 0:
			p.di("Repetir con los mismos cambios no revierte dos veces: pide otra vista previa y confirma lo que quede.")
		case confirmar:
		case x.Blocker != "":
			p.di("No se puede confirmar: %s", linea(x.Blocker))
		default:
			p.di("Para revertir, repite con %s--confirmar --motivo \"…\" --visto %s", enTronco, linea(x.Seen))
		}
	})
}
