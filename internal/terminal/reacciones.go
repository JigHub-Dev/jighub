package terminal

// ---- reacciones ----

import (
	"net/http"
	"net/url"
)

const optReaccion = "[--comentario ID] [--quitar]"

const ayudaReaccion = "Pone tu reacción (+1, -1, risa, celebrar, confuso, corazon, cohete u ojos) y, con --quitar, la quita.\nCon --comentario reaccionas a ese comentario en vez de a la descripción."

func ordenesReacciones() []orden {
	valores, marcas := []string{"comentario"}, []string{"quitar"}
	return []orden{
		{ruta: "issue reaccionar", args: "<org/proyecto> <número> <emoji>", opts: optReaccion, n: 3, valores: valores, marcas: marcas, hacer: (*peticion).issueReaccionar, ayuda: ayudaReaccion},
		{ruta: "propuesta reaccionar", args: "<org/proyecto> <número> <emoji>", opts: optReaccion, n: 3, valores: valores, marcas: marcas, hacer: (*peticion).propuestaReaccionar, ayuda: ayudaReaccion},
		{ruta: "cambio reaccionar", args: "<org/proyecto> <@N> <emoji>", opts: optReaccion, n: 3, valores: valores, marcas: marcas, hacer: (*peticion).cambioReaccionar, ayuda: ayudaReaccion},
		{ruta: "discusion reaccionar", args: "<org/proyecto> <número> <emoji>", opts: optReaccion, n: 3, valores: valores, marcas: marcas, hacer: (*peticion).discusionReaccionar, ayuda: ayudaReaccion},
		{ruta: "version reaccionar", args: "<org/proyecto> <etiqueta> <emoji>", opts: "[--quitar]", n: 3, marcas: marcas, hacer: (*peticion).versionReaccionar,
			ayuda: "Pone tu reacción (+1, -1, risa, celebrar, confuso, corazon, cohete u ojos) en una versión publicada y, con --quitar, la quita."},
	}
}

func (p *peticion) reaccionar(ruta string) error {
	emoji, comentario := p.args[2], p.valores["comentario"]
	var (
		q      url.Values
		cuerpo any
		metodo = http.MethodPost
	)
	if p.marcas["quitar"] {
		metodo = http.MethodDelete
		q = url.Values{"emoji": {emoji}}
		if comentario != "" {
			q.Set("comment_id", comentario)
		}
	} else {
		in := map[string]string{"emoji": emoji}
		if comentario != "" {
			in["comment_id"] = comentario
		}
		cuerpo = in
	}
	return hecho(p, metodo, ruta+"/reactions", q, cuerpo, func(r struct {
		Changed bool `json:"changed"`
		Reacted bool `json:"reacted"`
	}) {
		switch {
		case r.Reacted && r.Changed:
			p.di("Reacción puesta.")
		case r.Reacted:
			p.di("Ya tenías esa reacción.")
		case r.Changed:
			p.di("Reacción quitada.")
		default:
			p.di("No tenías esa reacción.")
		}
	})
}

func (p *peticion) issueReaccionar() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return p.reaccionar(ruta)
}

func (p *peticion) propuestaReaccionar() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	return p.reaccionar(ruta)
}

func (p *peticion) cambioReaccionar() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return p.reaccionar(ruta)
}

func (p *peticion) discusionReaccionar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	n, err := p.numeroArg(1)
	if err != nil {
		return err
	}
	return p.reaccionar(base + "/discussions/" + n)
}

func (p *peticion) versionReaccionar() error {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return err
	}
	return p.reaccionar(ruta)
}
