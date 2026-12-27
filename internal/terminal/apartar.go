package terminal

// Apartar una tarea para empezar («me encargo»). Todo lo decide /api/v1.

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

func ordenesApartar() []orden {
	return []orden{
		{ruta: "issue apartar", args: "<org/proyecto> <número>", opts: "[--soltar]", n: 2, marcas: []string{"soltar"}, hacer: (*peticion).issueApartar,
			ayuda: "Di que te encargas de una tarea para empezar (me encargo), o suéltala con --soltar. Caduca sola si no hay un comentario tuyo ni una propuesta que diga cerrarla."},
		{ruta: "issue apartadas", args: "[org/proyecto]", mas: 1, hacer: (*peticion).issueApartadas,
			ayuda: "Las tareas apartadas de un proyecto o, sin él, las tuyas y las de tus agentes."},
		{ruta: "proyecto apartar", args: "<org/proyecto>", opts: "[--activo si|no] [--dias N] [--tope N]", n: 1, valores: []string{"activo", "dias", "tope"}, hacer: (*peticion).proyectoApartar,
			ayuda: "Si en el proyecto se pueden apartar tareas. Sin opciones lo enseña; con ellas lo cambia, y eso es de personas."},
	}
}

type apartadaJSON struct {
	Org         string    `json:"org"`
	Project     string    `json:"project"`
	Number      int       `json:"number"`
	Title       string    `json:"title"`
	By          string    `json:"by"`
	Responsible string    `json:"responsible"`
	ExpiresAt   time.Time `json:"expires_at"`
	InProposal  bool      `json:"in_proposal"`
}

func (p *peticion) apartada(c apartadaJSON) {
	by := "alguien"
	if c.By != "" {
		by = "@" + linea(c.By)
	}
	if c.Responsible != "" {
		by += " (responde @" + linea(c.Responsible) + ")"
	}
	until := "hasta " + c.ExpiresAt.UTC().Format("2006-01-02 15:04") + p.tr(" UTC si no avanza")
	if c.InProposal {
		until = p.tr("con propuesta abierta")
	}
	p.di("%s/%s#%d  %s", linea(c.Org), linea(c.Project), c.Number, linea(c.Title))
	p.di("  la lleva %s, %s", by, until)
}

func (p *peticion) issueApartar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	n, err := p.numeroArg(1)
	if err != nil {
		return err
	}
	path := base + "/issues/" + n + "/claim"
	if p.marcas["soltar"] {
		return hecho(p, http.MethodDelete, path, nil, nil, func(struct{}) {
			p.di("Soltada: ya la puede tomar otra persona.")
		})
	}
	return hecho(p, http.MethodPut, path, nil, nil, func(c apartadaJSON) {
		p.di("Apartada. Cuenta en un comentario cómo vas para que no caduque.")
		p.apartada(c)
	})
}

func (p *peticion) issueApartadas() error {
	if len(p.args) == 0 {
		return leer(p, "/api/v1/user/claims", nil, func(list []apartadaJSON) {
			if len(list) == 0 {
				p.di("No tienes tareas apartadas.")
			}
			for _, c := range list {
				p.apartada(c)
			}
		})
	}
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/claims", nil, func(v struct {
		Settings struct {
			Enabled bool `json:"enabled"`
		} `json:"settings"`
		Claims []apartadaJSON `json:"claims"`
	}) {
		switch {
		case !v.Settings.Enabled:
			p.di("Este proyecto no deja apartar tareas.")
		case len(v.Claims) == 0:
			p.di("No hay tareas apartadas.")
		}
		for _, c := range v.Claims {
			p.apartada(c)
		}
	})
}

func (p *peticion) proyectoApartar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	in := map[string]any{}
	if v, ok := p.valores["activo"]; ok {
		if v != "si" && v != "no" {
			return uso("--activo es si o no.")
		}
		in["enabled"] = v == "si"
	}
	for _, f := range [][2]string{{"dias", "days"}, {"tope", "max_per_person"}} {
		v, ok := p.valores[f[0]]
		if !ok {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n < 1 {
			return uso("--" + f[0] + " es un número mayor que cero.")
		}
		in[f[1]] = n
	}
	show := func(enabled bool, days, max int) {
		state := "apagado"
		if enabled {
			state = "encendido"
		}
		p.di("Apartar tareas: %s", state)
		p.di("Caducan a los %d días sin avance; %d a la vez por persona.", days, max)
	}
	type settings struct {
		Enabled bool `json:"enabled"`
		Days    int  `json:"days"`
		Max     int  `json:"max_per_person"`
	}
	if len(in) > 0 {
		return hecho(p, http.MethodPatch, base+"/claims/settings", nil, in, func(v settings) { show(v.Enabled, v.Days, v.Max) })
	}
	return leer(p, base+"/claims", nil, func(v struct {
		Settings settings `json:"settings"`
	}) {
		show(v.Settings.Enabled, v.Settings.Days, v.Settings.Max)
	})
}
