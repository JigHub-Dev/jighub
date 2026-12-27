package terminal

// «jh accesos revisar»: lo que lleva tiempo sin usarse y retirarlo (internal/api/revision_de_accesos.go).

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func ordenesRevisionAccesos() []orden {
	return []orden{
		{ruta: "accesos revisar", args: "<org>", opts: "[--dias N]", n: 1, valores: []string{"dias"}, hacer: (*peticion).accesosRevisar,
			ayuda: "Cuentas y credenciales que llevan N días (90 si no lo dices) sin usarse, con su último uso anotado y la clave con la\nque se retiran. Solo quien es dueño de la organización."},
		{ruta: "accesos retirar", args: "<org>", opts: "--claves C1,C2 [--dias N] [--confirmar]", n: 1, valores: []string{"claves", "dias"}, marcas: []string{"confirmar"}, hacer: (*peticion).accesosRetirar,
			ayuda: "Retira lo que da «jh accesos revisar». Sin --confirmar solo dice qué se quitaría. Las credenciales las retira una persona."},
		{ruta: "accesos recordatorio", args: "<org>", opts: "[--activar | --apagar]", n: 1, marcas: []string{"activar", "apagar"}, hacer: (*peticion).accesosRecordatorio,
			ayuda: "Enciende o apaga el aviso trimestral a los dueños para revisar los accesos. Apagarlo es de una persona."},
	}
}

type revisionAccesoJSON struct {
	Key      string `json:"key"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Account  string `json:"account"`
	Role     string `json:"role"`
	LastUsed string `json:"last_used_at"`
	Blocked  string `json:"blocked"`
}

func (p *peticion) dias() (int, error) {
	v := p.valores["dias"]
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, uso("--dias es un número de días.")
	}
	return n, nil
}

func (p *peticion) accesosRevisar() error {
	ruta, err := p.rutaOrg("/access-review")
	if err != nil {
		return err
	}
	n, err := p.dias()
	if err != nil {
		return err
	}
	q := url.Values{}
	if n > 0 {
		q.Set("days", strconv.Itoa(n))
	}
	return leer(p, ruta, q, func(r struct {
		Days        int                  `json:"days"`
		Accounts    []revisionAccesoJSON `json:"accounts"`
		Credentials []revisionAccesoJSON `json:"credentials"`
		Remind      bool                 `json:"remind"`
	}) {
		todo := append(r.Accounts, r.Credentials...)
		if len(todo) == 0 {
			p.di("Nada lleva %d días sin usarse.", r.Days)
		}
		for _, x := range todo {
			nombre := x.Name
			if x.Kind == "cuenta" {
				nombre = "@" + x.Account
			}
			visto := p.tr("sin uso anotado")
			if x.LastUsed != "" {
				visto = "usado " + dia(x.LastUsed)
			}
			p.di("%s", partes(linea(x.Key), linea(x.Kind), linea(nombre), p.enClaroRol(x.Role), visto, linea(x.Blocked)))
		}
		if !r.Remind {
			p.di("El recordatorio a los dueños está apagado.")
		}
	})
}

func (p *peticion) accesosRetirar() error {
	ruta, err := p.rutaOrg("/access-review")
	if err != nil {
		return err
	}
	n, err := p.dias()
	if err != nil {
		return err
	}
	claves := []string{}
	for _, c := range strings.Split(p.valores["claves"], ",") {
		if c = strings.TrimSpace(c); c != "" {
			claves = append(claves, c)
		}
	}
	if len(claves) == 0 {
		return uso("Di qué retirar con --claves (las da «jh accesos revisar»).")
	}
	cuerpo := map[string]any{"keys": claves, "days": n, "confirm": p.marcas["confirmar"]}
	return enBloque(p, http.MethodPost, ruta, nil, cuerpo, func(r struct {
		Applied bool `json:"applied"`
		Results []struct {
			Key    string `json:"key"`
			Name   string `json:"name"`
			Done   bool   `json:"done"`
			Detail string `json:"detail"`
		} `json:"results"`
	}) {
		for _, x := range r.Results {
			que := x.Detail
			if x.Done {
				que = "retirado"
			}
			p.di("%s", partes(linea(x.Key), linea(x.Name), linea(que)))
		}
		if !r.Applied {
			p.di("No se ha cambiado nada. Añade --confirmar para retirar.")
		}
	})
}

func (p *peticion) accesosRecordatorio() error {
	ruta, err := p.rutaOrg("/access-review/reminder")
	if err != nil {
		return err
	}
	if p.marcas["activar"] == p.marcas["apagar"] {
		return uso("Di --activar o --apagar.")
	}
	return hecho(p, http.MethodPut, ruta, nil, map[string]any{"remind": p.marcas["activar"]}, func(r struct {
		Remind bool `json:"remind"`
	}) {
		if r.Remind {
			p.di("Recordatorio encendido.")
		} else {
			p.di("Recordatorio apagado.")
		}
	})
}
