package terminal

// «jh duplicados»: antes de abrir un issue o una discusión, los que ya hay con un título parecido.

import (
	"net/url"
	"strconv"
)

func ordenesDuplicados() []orden {
	return []orden{
		{ruta: "duplicados", args: "<org/proyecto> \"<título>\"", opts: "[--discusiones]", n: 2, marcas: []string{"discusiones"}, hacer: (*peticion).duplicados,
			ayuda: "Antes de abrir un issue (o, con --discusiones, una discusión): los que ya hay con un título parecido."},
	}
}

func (p *peticion) duplicados() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{"title": {p.args[1]}}
	if p.marcas["discusiones"] {
		q.Set("kind", "discussion")
	}
	return leer(p, base+"/possible-duplicates", q, func(d struct {
		Data []struct {
			Number int    `json:"number"`
			Title  string `json:"title"`
			Open   bool   `json:"open"`
		} `json:"data"`
	}) {
		if len(d.Data) == 0 {
			p.di("No hay ninguno con un título parecido.")
		}
		for _, c := range d.Data {
			estado := "abierto"
			if !c.Open {
				estado = "cerrado"
			}
			p.di("%s", partes("#"+strconv.Itoa(c.Number), estado, linea(c.Title)))
		}
		switch {
		case len(d.Data) == 0:
		case p.marcas["discusiones"]:
			p.di("Léelas con «discusion ver»; la repetida se cierra con «discusion cerrar … --duplicada-de N» (la tuya o si moderas).")
		default:
			p.di("Léelos con «issue ver»; el repetido se cierra con «issue cerrar … --duplicado-de N» (el tuyo o si mantienes).")
		}
	})
}
