package terminal

// Cancelar la corrida del verificador en marcha: lo mismo que el botón de Verificación en la web y que `cancel_verification`
// de /mcp.

import "net/http"

var ordenVerificacionCancelar = orden{ruta: "verificacion cancelar", args: "<org/proyecto>", n: 1, hacer: (*peticion).verificacionCancelar,
	ayuda: "Detiene la corrida del verificador que está en marcha: no anota resultado ni revierte nada. Pide permiso de ajustar el proyecto."}

func (p *peticion) verificacionCancelar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, base+"/verification/cancel", nil, nil, func(x struct {
		Cancelled bool   `json:"cancelled"`
		Tip       uint64 `json:"tip"`
	}) {
		if !x.Cancelled {
			p.di("No había ninguna corrida en marcha.")
			return
		}
		p.di("Cancelada la corrida sobre @%d.", x.Tip)
	})
}
