package terminal

// «jh cambio pruebas»: las pruebas que un @N dejó más flojas (internal/api/pruebas_debilitadas.go).

import "jighub/internal/enclaro"

func ordenesPruebasDebilitadas() []orden {
	return []orden{
		{ruta: "cambio pruebas", args: "<org/proyecto> <@N>", n: 2, hacer: (*peticion).cambioPruebas,
			ayuda: "Las pruebas que un cambio dejó más flojas: borradas, saltadas, con menos comprobaciones o casos, o puestas a correr solas, y\ncuántas pruebas nuevas trae. Es un aviso: no bloquea nada."},
	}
}

func (p *peticion) cambioPruebas() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/weakened-tests", nil, func(x struct {
		Warnings []struct {
			Kind       string `json:"kind"`
			Path       string `json:"path"`
			Test       string `json:"test"`
			Line       int    `json:"line"`
			LineBefore int    `json:"line_before"`
			Before     int    `json:"before"`
			After      int    `json:"after"`
		} `json:"warnings"`
		NewTests int `json:"new_tests"`
	}) {
		if len(x.Warnings) == 0 {
			p.di("Ninguna prueba debilitada. Pruebas nuevas: %d.", x.NewTests)
			return
		}
		p.di("Pruebas debilitadas: %d. Pruebas nuevas: %d.", len(x.Warnings), x.NewTests)
		for _, w := range x.Warnings {
			donde := linea(w.Path)
			switch {
			case w.Line > 0:
				donde += ":" + n10(uint64(w.Line))
			case w.LineBefore > 0:
				donde += p.tr(" (antes en la línea ") + n10(uint64(w.LineBefore)) + ")"
			}
			p.di("- %s: %s · %s", enclaro.PruebaDebilitada(w.Kind, w.Before, w.After), donde, linea(w.Test))
		}
	})
}
