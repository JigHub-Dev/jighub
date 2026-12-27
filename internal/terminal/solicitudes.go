package terminal

// Pedir revisión de un cambio @N, ver las que esperan y retirar una. Quién puede lo decide el servidor.

import (
	"net/http"
	"strings"
	"time"
)

func ordenesSolicitudes() []orden {
	return []orden{
		{ruta: "revision pedidas", args: "<org/proyecto> <@N>", n: 2, hacer: (*peticion).revisionPedidas,
			ayuda: "Las revisiones pedidas de un cambio que todavía esperan, con su id."},
		{ruta: "revision pedir", args: "<org/proyecto> <@N> <quién>", opts: "[--nota T] [--uno]", n: 3, valores: []string{"nota"}, marcas: []string{"uno"}, hacer: (*peticion).revisionPedir,
			ayuda: "Pide a una persona o un agente del proyecto, o a «org/equipo» (con --uno, a una sola de sus personas), que revise un cambio."},
		{ruta: "revision retirar", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).revisionRetirar,
			ayuda: "Retira una revisión pedida: el id lo enseña «revision pedidas». Un agente solo retira las que pidió o le pidieron."},
	}
}

type solicitudesAPI struct {
	Requests []struct {
		ID          string    `json:"id"`
		Reviewer    string    `json:"reviewer"`
		RequestedBy string    `json:"requested_by"`
		Note        string    `json:"note"`
		RequestedAt time.Time `json:"requested_at"`
	} `json:"review_requests"`
}

func (p *peticion) pintarSolicitudes(s solicitudesAPI) {
	if len(s.Requests) == 0 {
		p.di("Nadie tiene una revisión pedida en este cambio.")
	}
	for _, r := range s.Requests {
		p.di("%s", partes(linea(r.ID), arroba(r.Reviewer), p.tr("pedida por ")+linea(r.RequestedBy), fecha(r.RequestedAt)))
		p.cuerpo(r.Note)
	}
}

func (p *peticion) revisionPedidas() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/review-requests", nil, p.pintarSolicitudes)
}

func (p *peticion) revisionPedir() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	in := map[string]any{"reviewer": p.args[2], "note": p.valores["nota"]}
	if p.marcas["uno"] {
		in["one"] = true
	}
	return hecho(p, http.MethodPost, ruta+"/review-requests", nil, in, func(s solicitudesAPI) {
		p.pintarSolicitudes(s)
		for _, r := range s.Requests {
			if strings.EqualFold(r.Reviewer, strings.TrimPrefix(p.args[2], "@")) {
				p.paraDeshacer("revision retirar", p.args[0], r.ID)
			}
		}
	})
}

func (p *peticion) revisionRetirar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	id, err := p.idArg(1)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, base+"/review-requests/"+id, nil, nil, func(struct{}) { p.di("Solicitud retirada.") })
}
