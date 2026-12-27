package terminal

// Quién puede crear una cuenta: GET /api/v1/instance/registration. Solo para la persona que administra la instalación.

import (
	"net/http"
	"strings"
)

var ordenAltasInstalacion = orden{ruta: "instalacion registro", hacer: (*peticion).instalacionRegistro,
	ayuda: "Quién puede crear una cuenta hoy, con qué dominios y topes. Solo para quien administra la instalación, con un token sin\nrecortar."}

var ordenAltasInstalacionPoner = orden{ruta: "instalacion registro poner",
	opts:    "[--modo invitacion|cerrado|como-config] [--dominios a,b|ninguno] [--bloqueados a,b|ninguno]",
	valores: []string{"modo", "dominios", "bloqueados"}, hacer: (*peticion).instalacionRegistroPoner,
	ayuda: "Cierra las altas sin reiniciar: con invitación o cerrado, y qué dominios de correo entran o no. --dominios y --bloqueados\nsustituyen la lista entera; «ninguno» la quita. Solo cierra: nunca abre más que la configuración del servidor. «--modo\ncomo-config» quita solo el cierre del registro. Solo para quien administra la instalación, con un token sin recortar que lleve\ninstance.manage."}

func (p *peticion) instalacionRegistroPoner() error {
	body := map[string]any{}
	if v := p.valores["modo"]; v != "" {
		policy, ok := map[string]string{"invitacion": "invite", "cerrado": "closed", "como-config": ""}[v]
		if !ok {
			return uso("--modo es invitacion, cerrado o como-config.")
		}
		body["closed_by_admin"] = policy
	}
	for flag, field := range map[string]string{"dominios": "admin_domains", "bloqueados": "admin_blocked_domains"} {
		v := p.valores[flag]
		if v == "" {
			continue
		}
		list := []string{}
		if v != "ninguno" {
			list = strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' })
		}
		body[field] = list
	}
	if len(body) == 0 {
		return uso("Di qué cerrar: --modo, --dominios o --bloqueados.")
	}
	return p.pedirRegistro(http.MethodPut, body)
}

func (p *peticion) instalacionRegistro() error { return p.pedirRegistro(http.MethodGet, nil) }

func (p *peticion) pedirRegistro(method string, body any) error {
	type estado struct {
		Effective      string   `json:"effective"`
		Configured     string   `json:"configured"`
		ClosedByAdmin  string   `json:"closed_by_admin"`
		ConfigDomains  []string `json:"config_domains"`
		ConfigBlocked  []string `json:"config_blocked_domains"`
		AdminDomains   []string `json:"admin_domains"`
		AdminBlocked   []string `json:"admin_blocked_domains"`
		Accounts       int      `json:"accounts"`
		MaxAccounts    int      `json:"max_accounts"`
		SignupsLastDay int      `json:"signups_last_day"`
		SignupsPerDay  int      `json:"signups_per_day"`
	}
	return hecho(p, method, "/api/v1/instance/registration", nil, body, func(x estado) {
		p.di("Registro: %s (configuración: %s)", linea(x.Effective), linea(x.Configured))
		if x.ClosedByAdmin != "" {
			p.di("Cerrado desde la administración: %s", linea(x.ClosedByAdmin))
		}
		for _, d := range []struct {
			titulo string
			lista  []string
		}{{p.tr("Solo estos dominios (configuración)"), x.ConfigDomains}, {p.tr("Solo estos dominios (administración)"), x.AdminDomains},
			{p.tr("Dominios bloqueados (configuración)"), x.ConfigBlocked}, {p.tr("Dominios bloqueados (administración)"), x.AdminBlocked}} {
			if len(d.lista) > 0 {
				p.di("%s: %s", d.titulo, linea(strings.Join(d.lista, ", ")))
			}
		}
		p.di("Cuentas de personas: %d (tope %d; 0 es sin tope)", x.Accounts, x.MaxAccounts)
		p.di("Altas en 24 horas: %d (tope %d; 0 es sin tope)", x.SignupsLastDay, x.SignupsPerDay)
	})
}
