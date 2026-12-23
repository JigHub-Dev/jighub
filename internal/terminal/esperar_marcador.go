package terminal

// «jh esperar version» y «jh esperar marcador»: que una versión quede publicada (también la programada) y que un marcador se
// mueva. Cuándo, lo dice internal/espera, como en wait_for. Con --json va además «wait», como en «esperar propuesta».

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"jighub/internal/espera"
)

// sueltaDe es vistazoDe con el «wait» de --json.
func (p *peticion) sueltaDe(r espera.Resultado, motivo string, datos []byte) vistazo {
	v := p.vistazoDe(r, datos, nil)
	outcome, dicho := "pending", v.falta
	switch {
	case r.Hecho != "":
		outcome, dicho = "done", r.Hecho
	case r.Imposible != "":
		outcome, dicho = "failed", strings.TrimSpace(r.Imposible+" "+linea(r.Ajeno))
	}
	v.datos = conEspera(datos, outcome, motivo, dicho)
	return v
}

func (p *peticion) esperarVersion() error {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return err
	}
	return p.aguardar(func() (vistazo, error) {
		datos, err := p.api(http.MethodGet, ruta, nil, nil)
		if err != nil {
			return vistazo{}, err
		}
		var x espera.Version
		if json.Unmarshal(datos, &x) != nil || x.State == "" {
			return vistazo{}, noSeEntiende()
		}
		r, motivo := espera.Publicacion(x)
		v := p.sueltaDe(r, motivo, datos)
		if x.State == "draft" {
			v.paso = espera.HastaPublicar(x.PublishAt, p.e.Ahora(), pasoEspera)
		}
		return v, nil
	})
}

func (p *peticion) esperarMarcador() error {
	ruta, q, err := p.marcadoresRuta()
	if err != nil {
		return err
	}
	nombre, err := p.marcadorNombre()
	if err != nil {
		return err
	}
	var desde uint64
	visto := false
	if texto, hay := p.valores["desde"]; hay {
		if desde, err = numero(strings.TrimPrefix(texto, "@"), "El cambio"); err != nil {
			return err
		}
		visto = true
	}
	return p.aguardar(func() (vistazo, error) {
		datos, err := p.api(http.MethodGet, ruta+"/"+url.PathEscape(nombre)+"/history", q, nil)
		if err != nil {
			return vistazo{}, err
		}
		var x espera.Marcador
		if json.Unmarshal(datos, &x) != nil || x.Name == "" {
			return vistazo{}, noSeEntiende()
		}
		if !visto {
			desde, visto = x.Tx, true
		}
		r, motivo := espera.Movido(x, desde)
		return p.sueltaDe(r, motivo, datos), nil
	})
}
