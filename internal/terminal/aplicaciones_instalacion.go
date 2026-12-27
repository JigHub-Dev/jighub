package terminal

// La revisión del directorio de aplicaciones: /api/v1/instance/app-reviews. Solo para quien administra la instalación.

import (
	"net/http"
	"net/url"
	"strings"
)

const rutaRevisionApps = "/api/v1/instance/app-reviews"

const paraRevisarApps = "\nSolo para quien administra la instalación, con un token sin recortar que lleve instance.manage."

var ordenAppsRevision = orden{ruta: "instalacion aplicaciones", hacer: (*peticion).instalacionApps,
	ayuda: "Las fichas del directorio por revisar y las aplicaciones retiradas.\nSolo para quien administra la instalación, con un token sin recortar."}

var ordenAppsAprobar = orden{ruta: "instalacion aplicaciones aprobar", args: "<id> <revisión>", n: 2, hacer: (*peticion).instalacionAppAprobar,
	ayuda: "Publica una ficha; la revisión es la que sale en «jh instalacion aplicaciones»." + paraRevisarApps}

var ordenAppsRechazar = orden{ruta: "instalacion aplicaciones rechazar", args: "<id> <revisión>", n: 2, opts: "--motivo TEXTO", valores: []string{"motivo"},
	hacer: (*peticion).instalacionAppRechazar, ayuda: "Devuelve una ficha a quien la presentó, con lo que tiene que cambiar." + paraRevisarApps}

var ordenAppsRetirar = orden{ruta: "instalacion aplicaciones retirar", args: "<client_id>", n: 1, opts: "--motivo TEXTO", valores: []string{"motivo"},
	hacer: (*peticion).instalacionAppRetirar, ayuda: "Retira una aplicación de toda la instalación y revoca sus autorizaciones." + paraRevisarApps}

var ordenAppsRestaurar = orden{ruta: "instalacion aplicaciones restaurar", args: "<id>", n: 1, hacer: (*peticion).instalacionAppRestaurar,
	ayuda: "Devuelve una aplicación retirada; lo revocado no revive." + paraRevisarApps}

func (p *peticion) instalacionApps() error {
	return hecho(p, http.MethodGet, rutaRevisionApps, nil, nil, func(x struct {
		Pending []struct {
			ID       string   `json:"id"`
			ClientID string   `json:"client_id"`
			Name     string   `json:"name"`
			Summary  string   `json:"summary"`
			Home     string   `json:"homepage_url"`
			Scopes   []string `json:"scopes"`
			Revision int      `json:"revision"`
		} `json:"pending"`
		Withdrawn []struct {
			ID       string `json:"id"`
			ClientID string `json:"client_id"`
			Name     string `json:"name"`
			Reason   string `json:"reason"`
		} `json:"withdrawn"`
	}) {
		if len(x.Pending) == 0 {
			p.di("No hay fichas por revisar.")
		}
		for _, a := range x.Pending {
			p.di("%s revisión %d: %s (%s)", linea(a.ID), a.Revision, linea(a.Name), linea(a.ClientID))
			p.di("  %s %s", linea(a.Summary), linea(a.Home))
			p.di("  Pide: %s", linea(strings.Join(a.Scopes, ", ")))
		}
		for _, a := range x.Withdrawn {
			p.di("RETIRADA %s: %s (%s). %s", linea(a.ID), linea(a.Name), linea(a.ClientID), linea(a.Reason))
		}
	})
}

// rutaDeFicha es la ruta de una decisión sobre la ficha dada como primer argumento.
func (p *peticion) rutaDeFicha(accion string) (string, error) {
	id := p.args[0]
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/?#%") {
		return "", uso("La ficha se da con su identificador, como sale en «jh instalacion aplicaciones».")
	}
	return rutaRevisionApps + "/" + url.PathEscape(id) + "/" + accion, nil
}

func (p *peticion) decidirFicha(ruta string, cuerpo any, hecha string) error {
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, func(struct{}) { p.di("%s", hecha) })
}

func (p *peticion) instalacionAppAprobar() error {
	ruta, err := p.rutaDeFicha("approve")
	if err != nil {
		return err
	}
	n, err := numero(p.args[1], "La revisión")
	if err != nil {
		return err
	}
	return p.decidirFicha(ruta, map[string]any{"revision": n}, "Ficha publicada.")
}

func (p *peticion) instalacionAppRechazar() error {
	ruta, err := p.rutaDeFicha("reject")
	if err != nil {
		return err
	}
	n, err := numero(p.args[1], "La revisión")
	if err != nil {
		return err
	}
	motivo := strings.TrimSpace(p.valores["motivo"])
	if motivo == "" {
		return uso("Di qué tiene que cambiar con --motivo.")
	}
	return p.decidirFicha(ruta, map[string]any{"revision": n, "note": motivo}, p.tr("Ficha devuelta a quien la presentó."))
}

func (p *peticion) instalacionAppRetirar() error {
	motivo := strings.TrimSpace(p.valores["motivo"])
	if motivo == "" {
		return uso("Di por qué con --motivo.")
	}
	return p.decidirFicha(rutaRevisionApps+"/withdraw", map[string]any{"client_id": p.args[0], "reason": motivo}, p.tr("Aplicación retirada."))
}

func (p *peticion) instalacionAppRestaurar() error {
	ruta, err := p.rutaDeFicha("restore")
	if err != nil {
		return err
	}
	return p.decidirFicha(ruta, nil, p.tr("Aplicación devuelta."))
}
