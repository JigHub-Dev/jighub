package terminal

// El aviso de la pantalla de entrada: /api/v1/instance/signin-notice. Solo para la persona que administra la instalación.

import (
	"net/http"
	"strings"
)

var ordenAvisoEntrada = orden{ruta: "instalacion aviso-entrada", hacer: (*peticion).instalacionAvisoEntrada,
	ayuda: "El aviso de uso o las condiciones que se enseñan en la pantalla de entrada. Solo para quien administra la instalación,\ncon un token sin recortar."}

var ordenAvisoEntradaPoner = orden{ruta: "instalacion aviso-entrada poner", args: "<texto>", n: 1, hacer: (*peticion).instalacionAvisoEntradaPoner,
	ayuda: "Pone el aviso de la pantalla de entrada (texto plano, un párrafo por línea, entre comillas). Lo ve cualquiera que llegue.\nPide un token sin recortar que lleve instance.manage."}

var ordenAvisoEntradaQuitar = orden{ruta: "instalacion aviso-entrada quitar", hacer: (*peticion).instalacionAvisoEntradaQuitar,
	ayuda: "Quita el aviso de la pantalla de entrada. Pide un token sin recortar que lleve instance.manage."}

type avisoDeEntrada struct {
	Text string `json:"text"`
}

func (p *peticion) verAvisoEntrada(x avisoDeEntrada) {
	if x.Text == "" {
		p.di("No hay aviso en la pantalla de entrada.")
		return
	}
	for _, l := range strings.Split(x.Text, "\n") {
		p.di("%s", linea(l))
	}
}

func (p *peticion) instalacionAvisoEntrada() error {
	return hecho(p, http.MethodGet, "/api/v1/instance/signin-notice", nil, nil, p.verAvisoEntrada)
}

func (p *peticion) instalacionAvisoEntradaPoner() error {
	if strings.TrimSpace(p.args[0]) == "" { // vacío lo quitaría: para eso está «quitar»
		return uso("Di el texto del aviso entre comillas.")
	}
	return hecho(p, http.MethodPut, "/api/v1/instance/signin-notice", nil, map[string]string{"text": p.args[0]}, p.verAvisoEntrada)
}

func (p *peticion) instalacionAvisoEntradaQuitar() error {
	return hecho(p, http.MethodPut, "/api/v1/instance/signin-notice", nil, map[string]string{"text": ""}, p.verAvisoEntrada)
}
