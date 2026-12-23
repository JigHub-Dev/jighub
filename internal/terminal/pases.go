package terminal

// Pedir un pase para saltarse una congelación. Aprobarlo es de otra persona, en la web.

import (
	"net/http"
	"net/url"
	"strings"
	"time"
)

type paseJSON struct {
	ID        string    `json:"id"`
	WindowID  string    `json:"window_id"`
	User      string    `json:"user"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
}

func (p *peticion) pedirPase() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	id, err := p.idArg(1)
	if err != nil {
		return err
	}
	motivo := strings.TrimSpace(p.valores["motivo"])
	if motivo == "" {
		return uso("Falta --motivo.")
	}
	return hecho(p, http.MethodPost, ruta+"/freezes/"+url.PathEscape(id)+"/pass-requests", nil, map[string]any{"reason": motivo},
		func(x paseJSON) {
			p.di("Pase pedido (%s). Lo decide una persona en la web; te llega un aviso con la respuesta.", linea(x.ID))
		})
}

func (p *peticion) pasesPedidos() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta+"/freezes/pass-requests", q, "No hay pases pedidos sin decidir.", func(x paseJSON) {
		p.di("%s", partes(linea(x.ID), "@"+linea(x.User), "ventana "+linea(x.WindowID), fecha(x.CreatedAt), linea(x.Reason)))
	})
}

func (p *peticion) retirarPase() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	id, err := p.idArg(1)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta+"/freezes/pass-requests/"+url.PathEscape(id), nil, nil, func(struct{}) { p.di("Petición retirada.") })
}
