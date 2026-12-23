package terminal

// «jh proyecto anuncio»: la línea con fecha de fin que sale arriba de las páginas de un proyecto (…/announcement).

import (
	"net/http"
	"strings"
	"time"
)

var ordenProyectoAnuncio = orden{ruta: "proyecto anuncio", args: "<org/proyecto>", opts: "[--texto T | --texto-de ARCHIVO] [--dias N] [--quitar]", n: 1,
	valores: []string{"texto", "texto-de", "dias"}, marcas: []string{"quitar"}, hacer: (*peticion).proyectoAnuncio,
	ayuda: "El anuncio que sale arriba de las páginas del proyecto a quien puede verlo. Sin opciones lo enseña; con --texto lo publica (7 días, o\nlos de --dias, hasta 30) y con --quitar lo retira. Publicar y quitar piden project.settings."}

type avisoDeProyecto struct {
	Text string     `json:"text"`
	Ends *time.Time `json:"ends_at"`
}

func (p *peticion) proyectoAnuncio() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	ruta := base + "/announcement"
	texto, err := p.texto("texto", false)
	if err != nil {
		return err
	}
	dias := 0
	if v := p.valores["dias"]; v != "" {
		n, err := numero(v, "--dias")
		if err != nil {
			return err
		}
		dias = int(n)
	}
	enseña := func(v avisoDeProyecto) {
		if v.Text == "" || v.Ends == nil {
			p.di("No hay ningún anuncio.")
			return
		}
		p.di("%s", linea(v.Text))
		p.di("Se enseña hasta el %s UTC.", v.Ends.UTC().Format("2006-01-02 15:04"))
	}
	switch {
	case p.marcas["quitar"]:
		if texto != "" || dias != 0 {
			return uso("Con --quitar no van --texto ni --dias.")
		}
		return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Anuncio quitado.") })
	case strings.TrimSpace(texto) != "":
		return hecho(p, http.MethodPut, ruta, nil, map[string]any{"text": texto, "days": dias}, enseña)
	case dias != 0:
		return uso("--dias va con --texto.")
	}
	return leer(p, ruta, nil, enseña)
}
