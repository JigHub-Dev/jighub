package terminal

// Correo de prueba: POST /api/v1/instance/mail-test. Solo para la persona que administra la instalación.

import (
	"encoding/json"
	"net/http"
)

var ordenProbarCorreo = orden{ruta: "instalacion probar-correo", hacer: (*peticion).instalacionProbarCorreo,
	ayuda: "Comprueba el servidor de correo de la instalación y manda un mensaje de prueba a la dirección de tu cuenta, nunca a otra.\nSolo para quien administra la instalación, con un token sin recortar que lleve instance.manage."}

func (p *peticion) instalacionProbarCorreo() error {
	type prueba struct {
		OK      bool `json:"ok"`
		Results []struct {
			State  string `json:"state"`
			Name   string `json:"name"`
			Detail string `json:"detail"`
			Remedy string `json:"remedy"`
		} `json:"results"`
	}
	datos, err := p.api(http.MethodPost, "/api/v1/instance/mail-test", nil, nil)
	if err != nil {
		return err
	}
	if err := pintarRespuesta(p, datos, func(x prueba) {
		for _, r := range x.Results {
			p.di("%s %s: %s", p.enClaro(r.State), linea(r.Name), linea(r.Detail))
			if r.Remedy != "" {
				p.di("  %s", linea(r.Remedy))
			}
		}
		if x.OK {
			p.di("Enviado a la dirección de tu cuenta.")
		} else {
			p.di("El correo no funciona.")
		}
	}); err != nil {
		return err
	}
	var x prueba
	if json.Unmarshal(datos, &x) != nil {
		return noSeEntiende()
	}
	if !x.OK {
		return fallo(salidaOtro, "La prueba de correo falló.")
	}
	return nil
}
