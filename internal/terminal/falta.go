package terminal

import (
	"strconv"

	"jighub/internal/terminalid"
)

// propuestaFalta enseña lo que le falta a una propuesta para unirse.
func (p *peticion) propuestaFalta() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/missing", nil, func(x struct {
		Number  int    `json:"number"`
		Version int    `json:"version"`
		State   string `json:"state"`
		Ready   bool   `json:"ready"`
		// NewVersion, solo para quien la propuso desde un derivado: la orden que sube otra versión.
		NewVersion string `json:"new_version_command"`
		Items      []struct {
			Key      string   `json:"key"`
			State    string   `json:"state"`
			Title    string   `json:"title"`
			Detail   string   `json:"detail"`
			Who      string   `json:"who"`
			Action   string   `json:"action"`
			Optional bool     `json:"optional"`
			Paths    []string `json:"paths"`
		} `json:"items"`
	}) {
		listo := p.tr("no puedes unirla todavía")
		if x.Ready {
			listo = p.tr("puedes unirla")
		}
		p.di("Propuesta #%d, versión %d: %s.", x.Number, x.Version, listo)
		if x.State == "open" || x.State == "draft" {
			p.di("Para probarla en tu máquina: %s propuesta descargar %s %d (el proyecto como queda con ella, en una carpeta nueva; léelo antes de correrlo).",
				terminalid.Nombre, linea(p.args[0]), x.Number)
		}
		if x.NewVersion != "" {
			defer p.di(otraVersionDesdeDerivado, linea(x.NewVersion))
		}
		for _, n := range x.Items {
			estado := p.tr(map[string]string{"done": "cumplido", "missing": "falta", "blocked": "bloquea"}[n.State])
			if n.Optional {
				estado += p.tr(" (no impide unir)")
			}
			p.di("%s", partes(estado, linea(n.Title)))
			if n.Key == "changes" && n.State == "blocked" {
				yo, donde := terminalid.Nombre, linea(p.args[0])+" "+strconv.Itoa(x.Number)
				if x.NewVersion != "" {
					defer p.di("Lo que piden: %s propuesta comentarios %s %s", yo, linea(p.args[0]), strconv.Itoa(x.Number))
				} else {
					defer p.di("Si la propuesta es tuya: lo que piden, «%s propuesta comentarios %s»; lo corregido, «%s propuesta version %s --de %d» (o «%s proponer» desde tu derivado).", yo, donde, yo, donde, x.Version, yo)
				}
			}
			if n.State == "done" {
				continue
			}
			if n.Detail != "" {
				p.di("  %s", linea(n.Detail))
			}
			if n.Who != "" {
				p.di("  quién: %s", linea(n.Who))
			}
			for _, ruta := range n.Paths[:min(len(n.Paths), 10)] {
				p.di("  con %s: %s propuesta archivo %s %d %s --mezclado --a ARCHIVO (lo baja mezclado y dice cómo subirlo)",
					terminalid.Nombre, terminalid.Nombre, linea(p.args[0]), x.Number, paraOrden(linea(ruta)))
			}
			if n.Action != "" {
				p.di("  qué hacer: %s", linea(n.Action))
			}
			if n.Key == "approval" {
				p.di("  pedirla: %s propuesta revisores %s %d --poner CUENTA; quien revisa: %s propuesta revisar %s %d --version %d --visto-bueno",
					terminalid.Nombre, linea(p.args[0]), x.Number, terminalid.Nombre, linea(p.args[0]), x.Number, x.Version)
			}
		}
	})
}
