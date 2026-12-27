package terminal

// «jh cambio falta»: qué le queda a un @N, en una llamada (internal/api/cambio_falta.go).

import (
	"strings"

	"jighub/internal/declarado"
	"jighub/internal/enclaro"
	"jighub/internal/terminalid"
)

func ordenesCambioFalta() []orden {
	return []orden{
		{ruta: "cambio falta", args: "<org/proyecto> <@N>", n: 2, hacer: (*peticion).cambioFalta,
			ayuda: "Qué le queda a un cambio ya entrado: verificación, comprobaciones, reparos, hilos, revisiones pedidas y entornos. «Nada pendiente»\ncuando no queda nada. Para una propuesta, «propuesta falta»."},
	}
}

func (p *peticion) cambioFalta() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/missing", nil, func(x struct {
		Tx           uint64 `json:"tx"`
		Verification string `json:"verification"`
		OpenConcerns int    `json:"open_concerns"`
		OpenThreads  int    `json:"open_threads"`
		Reviewed     bool   `json:"reviewed"`
		Release      string `json:"release"`
		Environments []struct {
			Environment string `json:"environment"`
			Has         bool   `json:"has"`
		} `json:"environments"`
		Missing          []string `json:"missing"`
		Incomplete       []string `json:"incomplete"`
		declarado.Campos          // solo en un cambio subido con jig
	}) {
		estado := enclaro.Verificacion(x.Verification)
		if p.ingles {
			estado = p.enClaro(x.Verification)
		}
		revisado := p.tr("sin visto bueno de una persona (no bloquea)")
		if x.Reviewed {
			revisado = p.tr("revisado por una persona")
		}
		version := ""
		if x.Release != "" {
			version = p.tr("en ") + linea(x.Release)
		}
		p.di("@%s: %s", n10(x.Tx), partes(estado, revisado, version))
		if f := x.Faltan(); len(f) > 0 {
			p.di("Del origen falta: %s.", strings.Join(f, ", "))
		}
		var en []string
		for _, e := range x.Environments {
			if e.Has {
				en = append(en, e.Environment)
			}
		}
		if len(en) > 0 {
			p.di("Desplegado en: %s.", linea(strings.Join(en, ", ")))
		}
		if len(x.Missing) == 0 {
			p.di("Nada pendiente.")
		}
		for _, m := range x.Missing {
			p.di("- %s", linea(m))
		}
		if x.Verification == "reverted" || x.Verification == "suspect" {
			p.di("Por qué: %s verificacion por-que %s --cambio @%s.", terminalid.Nombre, linea(p.args[0]), n10(x.Tx))
		}
		if x.OpenConcerns+x.OpenThreads > 0 {
			p.di("Verlos: %s revisiones %s @%s y %s cambio comentarios %s @%s.", terminalid.Nombre, linea(p.args[0]), n10(x.Tx),
				terminalid.Nombre, linea(p.args[0]), n10(x.Tx))
		}
		if len(x.Incomplete) > 0 {
			p.di("No se pudo leer: %s.", linea(strings.Join(x.Incomplete, ", ")))
		}
	})
}
