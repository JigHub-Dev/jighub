package terminal

// Cuentas inactivas de la instalación: /api/v1/instance/inactive-accounts. Solo para la persona que la administra.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

var ordenInactivas = orden{ruta: "instalacion inactivas", opts: "[--dias N]", valores: []string{"dias"}, hacer: (*peticion).instalacionInactivas,
	ayuda: "Quién lleva tiempo sin actividad (30 días o más; sin --dias, los de la política o 90) y si se desactivan solas. Solo para\nquien administra la instalación, con un token sin recortar."}

var ordenInactivasDesactivar = orden{ruta: "instalacion inactivas desactivar", opts: "--dias N [--cuentas a,b]", valores: []string{"dias", "cuentas"}, hacer: (*peticion).instalacionInactivasDesactivar,
	ayuda: "Desactiva en bloque las cuentas con --dias o más sin actividad (con --cuentas, solo esas). No borra nada: se cortan sus\nsesiones y tokens y se pueden reactivar. Las que administran la instalación o dirigen solas una organización se quedan.\nPide un token sin recortar que lleve instance.manage."}

var ordenInactivasAutomatico = orden{ruta: "instalacion inactivas automatico", args: "<días|apagado>", n: 1, hacer: (*peticion).instalacionInactivasAutomatico,
	ayuda: "Enciende (30 días o más) o apaga la desactivación automática de cuentas inactivas; se aplica una vez por hora.\nPide un token sin recortar que lleve instance.manage."}

type cuentaInactiva struct {
	Handle     string `json:"handle"`
	LastActive string `json:"last_active"`
	Kept       string `json:"kept"`
}

func (p *peticion) instalacionInactivas() error {
	q := url.Values{}
	if v, set := p.valores["dias"]; set {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return uso("--dias es un número de días.")
		}
		q.Set("days", strconv.Itoa(n))
	}
	type lista struct {
		Days     int              `json:"days"`
		AutoDays int              `json:"auto_days"`
		Accounts []cuentaInactiva `json:"accounts"`
	}
	return hecho(p, http.MethodGet, "/api/v1/instance/inactive-accounts", q, nil, func(x lista) {
		if x.AutoDays == 0 {
			p.di("Desactivación automática: apagada.")
		} else {
			p.di("Desactivación automática: a los %d días.", x.AutoDays)
		}
		p.di("%d cuentas sin actividad en %d días o más", len(x.Accounts), x.Days)
		for _, c := range x.Accounts {
			seen := c.LastActive
			if seen == "" {
				seen = "nunca"
			}
			kept := ""
			if c.Kept != "" {
				kept = p.tr(" se queda: ") + linea(c.Kept)
			}
			p.di("%s última=%s%s", linea(c.Handle), linea(seen), kept)
		}
	})
}

func (p *peticion) instalacionInactivasDesactivar() error {
	n, err := strconv.Atoi(p.valores["dias"])
	if err != nil || n <= 0 {
		return uso("Di los días sin actividad con --dias N.")
	}
	body := map[string]any{"days": n}
	if v := p.valores["cuentas"]; v != "" {
		var handles []string
		for _, h := range strings.Split(v, ",") {
			if h = strings.TrimPrefix(strings.TrimSpace(h), "@"); h != "" {
				handles = append(handles, h)
			}
		}
		if len(handles) == 0 { // vacío sería «todas»
			return uso("--cuentas lleva nombres de cuenta separados por comas.")
		}
		body["handles"] = handles
	}
	type hecha struct {
		Disabled []string         `json:"disabled"`
		Kept     []cuentaInactiva `json:"kept"`
		Failed   []string         `json:"failed"`
	}
	return enBloque(p, http.MethodPost, "/api/v1/instance/inactive-accounts/disable", nil, body, func(x hecha) {
		p.di("Desactivadas: %d %s", len(x.Disabled), linea(strings.Join(x.Disabled, ", ")))
		for _, c := range x.Kept {
			p.di("Se queda %s: %s", linea(c.Handle), linea(c.Kept))
		}
		for _, f := range x.Failed {
			p.di("Sin desactivar %s", linea(f))
		}
	})
}

func (p *peticion) instalacionInactivasAutomatico() error {
	days := 0
	if p.args[0] != "apagado" {
		n, err := strconv.Atoi(p.args[0])
		if err != nil || n <= 0 {
			return uso("Di un número de días o «apagado».")
		}
		days = n
	}
	type politica struct {
		AutoDays int `json:"auto_days"`
	}
	return hecho(p, http.MethodPut, "/api/v1/instance/inactive-accounts/policy", nil, map[string]int{"days": days}, func(x politica) {
		if x.AutoDays == 0 {
			p.di("Desactivación automática: apagada.")
			return
		}
		p.di("Desactivación automática: a los %d días.", x.AutoDays)
	})
}
