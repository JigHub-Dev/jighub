package terminal

// El aviso de la instalación: /api/v1/instance/announcement. Cambiarlo es de quien la administra.

import (
	"net/http"
	"strings"
	"time"
)

const rutaAvisoInstalacion = "/api/v1/instance/announcement"

var ordenInstalacionAviso = orden{ruta: "instalacion aviso", opts: "[--texto T | --texto-de ARCHIVO] [--horas N | --hasta FECHA] [--desde FECHA] [--quitar]",
	valores: []string{"texto", "texto-de", "horas", "desde", "hasta"}, marcas: []string{"quitar"}, hacer: (*peticion).instalacionAviso,
	ayuda: "El aviso que sale arriba de todas las páginas de la instalación. Sin opciones lo enseña; con --texto lo publica (24 horas, o las de\n--horas, o hasta --hasta; --desde lo programa; las fechas en RFC 3339, 2026-12-31T09:00:00Z) y con --quitar lo retira.\nPublicar y quitar son de quien administra la instalación; con un token, sin recortar y con instance.manage."}

type avisoDeInstalacion struct {
	Text   string     `json:"text"`
	Starts *time.Time `json:"starts_at"`
	Ends   *time.Time `json:"ends_at"`
	Active bool       `json:"active"`
}

func (p *peticion) instalacionAviso() error {
	texto, err := p.texto("texto", false)
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"text": texto}
	if v := p.valores["horas"]; v != "" {
		n, err := numero(v, "--horas")
		if err != nil {
			return err
		}
		cuerpo["hours"] = n
	}
	for opcion, campo := range map[string]string{"desde": "starts_at", "hasta": "ends_at"} {
		if v := p.valores[opcion]; v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return uso("--" + opcion + " es una fecha como 2026-12-31T09:00:00Z.")
			}
			cuerpo[campo] = t.UTC().Format(time.RFC3339)
		}
	}
	enseña := func(v avisoDeInstalacion) {
		if v.Text == "" || v.Starts == nil || v.Ends == nil {
			p.di("No hay ningún aviso.")
			return
		}
		p.di("%s", linea(v.Text))
		estado := p.tr("A la vista")
		if !v.Active {
			estado = p.tr("No está a la vista")
		}
		p.di("%s: de %s a %s UTC.", estado, v.Starts.UTC().Format("2006-01-02 15:04"), v.Ends.UTC().Format("2006-01-02 15:04"))
	}
	switch {
	case p.marcas["quitar"]:
		if texto != "" || len(cuerpo) > 1 {
			return uso("Con --quitar no va nada más.")
		}
		return hecho(p, http.MethodDelete, rutaAvisoInstalacion, nil, nil, func(struct{}) { p.di("Aviso quitado.") })
	case strings.TrimSpace(texto) != "":
		return hecho(p, http.MethodPut, rutaAvisoInstalacion, nil, cuerpo, enseña)
	case len(cuerpo) > 1:
		return uso("--horas, --desde y --hasta van con --texto.")
	}
	return leer(p, rutaAvisoInstalacion, nil, enseña)
}
