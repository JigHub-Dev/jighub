package terminal

// Los sitios web de todos los proyectos: /api/v1/instance/sites. Solo para quien administra la instalación.

import (
	"net/http"
	"net/url"
	"strings"
)

const rutaSitiosInstalacion = "/api/v1/instance/sites"

const paraApagarSitios = "\nSolo para quien administra la instalación, con un token sin recortar que lleve instance.manage."

var ordenSitiosInstalacion = orden{ruta: "instalacion sitios", opts: "[--pagina N]", valores: []string{"pagina"}, hacer: (*peticion).instalacionSitios,
	ayuda: "Los sitios web de todos los proyectos y cuáles apagó la administración.\nSolo para quien administra la instalación, con un token sin recortar."}

var ordenSitiosApagar = orden{ruta: "instalacion sitios apagar", args: "<org/proyecto>", n: 1, opts: "--motivo TEXTO", valores: []string{"motivo"},
	hacer: (*peticion).instalacionSitiosApagar, ayuda: "Apaga el sitio de un proyecto y no deja volver a encenderlo; el motivo lo lee quien lo mantiene." + paraApagarSitios}

var ordenSitiosPermitir = orden{ruta: "instalacion sitios permitir", args: "<org/proyecto>", n: 1, hacer: (*peticion).instalacionSitiosPermitir,
	ayuda: "Quita el apagado de la administración; quien mantiene el proyecto decide si lo enciende." + paraApagarSitios}

type sitiosDeInstalacion struct {
	Sites []struct {
		Project       string `json:"project"`
		URL           string `json:"url"`
		Enabled       bool   `json:"enabled"`
		EnabledBy     string `json:"enabled_by"`
		BlockedAt     string `json:"blocked_at"`
		BlockedReason string `json:"blocked_reason"`
	} `json:"sites"`
	More bool `json:"more"`
}

func (p *peticion) instalacionSitios() error {
	q := url.Values{}
	if v := p.valores["pagina"]; v != "" {
		if _, err := numero(v, "--pagina"); err != nil {
			return err
		}
		q.Set("page", v)
	}
	return hecho(p, http.MethodGet, rutaSitiosInstalacion, q, nil, func(x sitiosDeInstalacion) {
		if len(x.Sites) == 0 {
			p.di("No hay sitios.")
			return
		}
		for _, s := range x.Sites {
			como := p.tr("apagado por su proyecto")
			switch {
			case s.BlockedAt != "":
				como = p.tr("APAGADO por la administración: ") + s.BlockedReason
			case s.Enabled:
				como = "publicado"
			}
			p.di("%s %s %s", linea(s.Project), linea(s.URL), linea(como))
		}
		if x.More {
			p.di("Hay más: --pagina.")
		}
	})
}

// rutaBloqueoDeSitio es la ruta del apagado del sitio del proyecto dado como argumento.
func (p *peticion) rutaBloqueoDeSitio() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	return rutaSitiosInstalacion + "/" + strings.TrimPrefix(base, "/api/v1/projects/") + "/block", nil
}

func (p *peticion) instalacionSitiosApagar() error {
	ruta, err := p.rutaBloqueoDeSitio()
	if err != nil {
		return err
	}
	motivo := strings.TrimSpace(p.valores["motivo"])
	if motivo == "" {
		return uso("Di por qué con --motivo.")
	}
	return hecho(p, http.MethodPost, ruta, nil, map[string]string{"reason": motivo}, func(struct{}) { p.di("Sitio apagado.") })
}

func (p *peticion) instalacionSitiosPermitir() error {
	ruta, err := p.rutaBloqueoDeSitio()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Permitido. Quien mantiene el proyecto puede volver a encenderlo.") })
}
