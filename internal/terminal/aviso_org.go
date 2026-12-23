package terminal

// El aviso de una organización para sus miembros.

import (
	"net/http"
	"strings"
	"time"
)

var ordenOrgAviso = orden{ruta: "organizacion aviso", args: "<organización>", opts: "[--texto T | --texto-de ARCHIVO] [--dias N] [--quitar]", n: 1,
	valores: []string{"texto", "texto-de", "dias"}, marcas: []string{"quitar"}, hacer: (*peticion).organizacionAviso,
	ayuda: "El aviso que ven los miembros arriba de las páginas de la organización. Sin opciones lo enseña; con --texto lo publica (7 días, o los de --dias, hasta 30) y con --quitar lo retira. Publicar y quitar son de dueños; con un token, permiso org.announce."}

type avisoDeOrg struct {
	Text string     `json:"text"`
	Ends *time.Time `json:"ends_at"`
}

func (p *peticion) organizacionAviso() error {
	ruta, err := p.rutaOrg("/announcement")
	if err != nil {
		return err
	}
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
	enseña := func(v avisoDeOrg) {
		if v.Text == "" || v.Ends == nil {
			p.di("No hay ningún aviso.")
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
		return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Aviso quitado.") })
	case strings.TrimSpace(texto) != "":
		return hecho(p, http.MethodPut, ruta, nil, map[string]any{"text": texto, "days": dias}, enseña)
	case dias != 0:
		return uso("--dias va con --texto.")
	}
	return leer(p, ruta, nil, enseña)
}
