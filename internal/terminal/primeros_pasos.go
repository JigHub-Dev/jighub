package terminal

// Cómo trabajar en un proyecto con jig: las órdenes de «Primeros pasos» de la web, en la terminal. jh solo las enseña, no las corre.

import "jighub/internal/authz"

func ordenesPrimerosPasos() []orden {
	return []orden{
		{ruta: "proyecto primeros-pasos", args: "<org/proyecto>", n: 1, hacer: (*peticion).proyectoPrimerosPasos,
			ayuda: "Las órdenes de jig para trabajar en el proyecto, en orden: entrar, traerlo, pedir carpeta y entrar el cambio."},
	}
}

func (p *peticion) proyectoPrimerosPasos() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	if !p.json() && p.soloRecibe(ruta) {
		p.di("Solo recibe. %s", authz.ReceiveOnlyPhrase)
		return nil
	}
	return leer(p, ruta+"/first-steps", nil, func(x struct {
		Where string `json:"where"`
		Steps []struct {
			Title   string `json:"title"`
			Command string `json:"command"`
			Note    string `json:"note"`
		} `json:"steps"`
	}) {
		if len(x.Steps) == 0 {
			p.di("Esta instalación no ofrece jig desde tu máquina: se cambia por la web o con «escribir».")
			return
		}
		for i, s := range x.Steps {
			p.di("%d. %s", i+1, linea(s.Title))
			if s.Command != "" {
				p.di("   %s", linea(s.Command))
			}
			if s.Note != "" {
				p.di("   %s", linea(s.Note))
			}
		}
	})
}
