package terminal

// La página de estado del servicio y sus incidentes: /api/v1/instance/status-page. Solo para quien administra la instalación.

import (
	"net/http"
	"net/url"
	"strings"
)

const rutaEstadoServicio = "/api/v1/instance/status-page"

const soloAdministraEstado = "\nSolo para quien administra la instalación, con un token sin recortar que lleve instance.manage."

const paraCambiarEstado = soloAdministraEstado

var ordenEstadoServicio = orden{ruta: "instalacion estado", hacer: (*peticion).instalacionEstado,
	ayuda: "La página de estado del servicio: si está publicada, cómo va cada parte y los incidentes con su identificador." + soloAdministraEstado}

var ordenEstadoPublicar = orden{ruta: "instalacion estado publicar", hacer: (*peticion).instalacionEstadoPublicar,
	ayuda: "Publica la página de estado: la ve cualquiera sin entrar." + paraCambiarEstado}

var ordenEstadoRetirar = orden{ruta: "instalacion estado retirar", hacer: (*peticion).instalacionEstadoRetirar,
	ayuda: "Retira la página de estado." + paraCambiarEstado}

var ordenIncidenteServicioAbrir = orden{ruta: "instalacion incidente abrir", args: "<título>", n: 1, opts: "(--texto T | --texto-de ARCHIVO) [--parte web|codigo|trabajos]",
	valores: []string{"texto", "texto-de", "parte"}, hacer: (*peticion).instalacionIncidenteAbrir,
	ayuda: "Abre un incidente del servicio con su primer texto; lo lee cualquiera que vea la página de estado." + paraCambiarEstado}

var ordenIncidenteServicioNota = orden{ruta: "instalacion incidente nota", args: "<id>", n: 1, opts: "(--texto T | --texto-de ARCHIVO)",
	valores: []string{"texto", "texto-de"}, hacer: (*peticion).instalacionIncidenteNota,
	ayuda: "Añade un texto a un incidente abierto (el identificador sale en «jh instalacion estado»)." + paraCambiarEstado}

var ordenIncidenteServicioCerrar = orden{ruta: "instalacion incidente cerrar", args: "<id>", n: 1, opts: "[--texto T | --texto-de ARCHIVO]",
	valores: []string{"texto", "texto-de"}, hacer: (*peticion).instalacionIncidenteCerrar,
	ayuda: "Cierra un incidente; sin texto queda «Resuelto.»." + paraCambiarEstado}

type incidenteDeServicio struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Part    string `json:"part"`
	Opened  string `json:"opened_at"`
	Closed  string `json:"closed_at"`
	Updates []struct {
		Body string `json:"body"`
		At   string `json:"at"`
	} `json:"updates"`
}

type estadoDeServicio struct {
	Public    bool `json:"public"`
	Followers int  `json:"followers"`
	Parts     []struct {
		Name string `json:"name"`
		OK   bool   `json:"ok"`
	} `json:"parts"`
	Open []incidenteDeServicio `json:"open"`
	Past []incidenteDeServicio `json:"past"`
}

func (p *peticion) diEstadoServicio(x estadoDeServicio) {
	publicada := p.tr("no publicada")
	if x.Public {
		publicada = "publicada"
	}
	p.di("Página de estado: %s. Siguen por correo: %d.", publicada, x.Followers)
	for _, part := range x.Parts {
		como := "responde"
		if !part.OK {
			como = p.tr("NO RESPONDE")
		}
		p.di("%s: %s", linea(part.Name), como)
	}
	if len(x.Open) == 0 {
		p.di("No hay incidentes abiertos.")
	}
	for _, in := range x.Open {
		p.di("ABIERTO %s %s (desde %s)", linea(in.ID), linea(in.Title), linea(in.Opened))
		for _, u := range in.Updates {
			p.di("  %s: %s", linea(u.At), linea(u.Body))
		}
	}
	for _, in := range x.Past {
		p.di("cerrado %s %s (%s a %s)", linea(in.ID), linea(in.Title), linea(in.Opened), linea(in.Closed))
	}
}

func (p *peticion) instalacionEstado() error {
	return hecho(p, http.MethodGet, rutaEstadoServicio, nil, nil, p.diEstadoServicio)
}

func (p *peticion) instalacionEstadoPublicar() error { return p.publicarEstado(true) }

func (p *peticion) instalacionEstadoRetirar() error { return p.publicarEstado(false) }

func (p *peticion) publicarEstado(publica bool) error {
	return hecho(p, http.MethodPut, rutaEstadoServicio, nil, map[string]bool{"public": publica}, p.diEstadoServicio)
}

func (p *peticion) instalacionIncidenteAbrir() error {
	texto, err := p.texto("texto", false)
	if err != nil {
		return err
	}
	if strings.TrimSpace(texto) == "" {
		return uso("Cuenta qué está pasando con --texto o --texto-de.")
	}
	body := map[string]string{"title": p.args[0], "body": texto, "part": p.valores["parte"]}
	return hecho(p, http.MethodPost, rutaEstadoServicio+"/incidents", nil, body, p.diEstadoServicio)
}

func (p *peticion) instalacionIncidenteNota() error { return p.anotarIncidente(false) }

func (p *peticion) instalacionIncidenteCerrar() error { return p.anotarIncidente(true) }

func (p *peticion) anotarIncidente(cerrar bool) error {
	texto, err := p.texto("texto", false)
	if err != nil {
		return err
	}
	if !cerrar && strings.TrimSpace(texto) == "" {
		return uso("Di qué contar con --texto o --texto-de.")
	}
	if id := p.args[0]; id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/?#%") {
		return uso("El incidente se da con su identificador, como sale en «jh instalacion estado».")
	}
	body := map[string]any{"body": texto, "close": cerrar}
	return hecho(p, http.MethodPost, rutaEstadoServicio+"/incidents/"+url.PathEscape(p.args[0]), nil, body, p.diEstadoServicio)
}
