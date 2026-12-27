package terminal

// ---- hitos de organización ----

import (
	"net/http"
	"net/url"
	"strings"
)

func ordenesHitosDeOrganizacion() []orden {
	cambiar := func(ruta, accion, args, opts string, valores []string, ayuda string) orden {
		return orden{ruta: ruta, args: args, opts: opts + " [--simular]", n: 2, valores: valores, marcas: []string{"simular"},
			ayuda: ayuda + " --simular dice en qué proyectos cambiaría y en cuáles fallaría sin escribir nada.",
			hacer: func(p *peticion) error { return p.hitoDeOrganizacion(accion) }}
	}
	return []orden{
		{ruta: "hito-org lista", args: "<organización>", opts: "[--estado open|closed|all]", n: 1, valores: []string{"estado"}, hacer: (*peticion).hitosDeOrganizacion,
			ayuda: "Los hitos de los proyectos de una organización juntos por título, con el avance sumado."},
		cambiar("hito-org crear", "create", "<organización> <título>", "--proyectos A,B [--fecha AAAA-MM-DD] ["+optTexto+"]", append([]string{"proyectos", "fecha"}, conTexto...),
			"Crea el mismo hito en varios proyectos."),
		cambiar("hito-org editar", "edit", "<organización> <título>", "[--titulo T] [--fecha AAAA-MM-DD] ["+optTexto+"] [--proyectos A,B]", append([]string{"titulo", "proyectos", "fecha"}, conTexto...),
			"Cambia lo que mandes de ese hito en los proyectos que lo tienen (o en los de --proyectos); con --fecha \"\" se quita la fecha."),
		cambiar("hito-org cerrar", "close", "<organización> <título>", "[--proyectos A,B]", []string{"proyectos"},
			"Cierra ese hito en los proyectos que lo tienen. Sus issues se quedan en él."),
		cambiar("hito-org reabrir", "reopen", "<organización> <título>", "[--proyectos A,B]", []string{"proyectos"},
			"Reabre ese hito en los proyectos que lo tienen."),
	}
}

type hitoDeOrg struct {
	Title      string  `json:"title"`
	State      string  `json:"state"`
	DueOn      *string `json:"due_on"`
	DueDiffers bool    `json:"due_differs"`
	Open       int     `json:"open_issues"`
	Closed     int     `json:"closed_issues"`
	Percent    int     `json:"percent"`
	Overdue    bool    `json:"overdue"`
	Projects   []struct {
		Project string `json:"project"`
		State   string `json:"state"`
		Open    int    `json:"open_issues"`
		Closed  int    `json:"closed_issues"`
	} `json:"projects"`
}

func (p *peticion) rutaHitosDeOrg() (string, error) {
	if p.args[0] == "" || p.args[0] == "." || p.args[0] == ".." || strings.Contains(p.args[0], "/") {
		return "", uso("Escribe el nombre de la organización.")
	}
	return "/api/v1/orgs/" + url.PathEscape(p.args[0]) + "/milestones", nil
}

func (p *peticion) hitosDeOrganizacion() error {
	ruta, err := p.rutaHitosDeOrg()
	if err != nil {
		return err
	}
	q := url.Values{}
	if v, ok := p.valores["estado"]; ok {
		q.Set("state", v)
	}
	return leer(p, ruta, q, func(d struct {
		Milestones []hitoDeOrg `json:"milestones"`
		Truncated  bool        `json:"truncated"`
	}) {
		if len(d.Milestones) == 0 {
			p.di("No hay hitos.")
		}
		for _, h := range d.Milestones {
			p.pintaHitoDeOrg(h)
		}
		if d.Truncated {
			p.di("Hay más proyectos de los que caben.")
		}
	})
}

func (p *peticion) pintaHitoDeOrg(h hitoDeOrg) {
	extra := ""
	if h.DueOn != nil {
		extra += p.tr(", para el ") + linea(*h.DueOn)
	}
	switch {
	case h.State == "closed":
		extra += ", cerrado"
	case h.Overdue:
		extra += ", vencido"
	}
	if h.DueDiffers {
		extra += " (fechas distintas entre proyectos)"
	}
	p.di("%s: %d %% (%d abiertas, %d cerradas%s)", linea(h.Title), h.Percent, h.Open, h.Closed, extra)
	for _, x := range h.Projects {
		cerrado := ""
		if x.State == "closed" {
			cerrado = ", cerrado"
		}
		p.di("  %s: %d abiertas, %d cerradas%s", linea(x.Project), x.Open, x.Closed, cerrado)
	}
}

func (p *peticion) hitoDeOrganizacion(accion string) error {
	ruta, err := p.rutaHitosDeOrg()
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"action": accion, "title": p.args[1]}
	if v, ok := p.valores["titulo"]; ok {
		cuerpo["new_title"] = v
	}
	if v, ok := p.valores["fecha"]; ok {
		cuerpo["due_on"] = v
	}
	_, conTextoDirecto := p.valores["texto"]
	_, conArchivo := p.valores["texto-de"]
	if conTextoDirecto || conArchivo {
		t, err := p.texto("texto", false)
		if err != nil {
			return err
		}
		cuerpo["description"] = t
	}
	var proyectos []string
	for _, x := range strings.Split(p.valores["proyectos"], ",") {
		if x = strings.TrimSpace(x); x != "" {
			proyectos = append(proyectos, x)
		}
	}
	if accion == "create" && len(proyectos) == 0 {
		return uso("Di dónde crearlo con --proyectos A,B.")
	}
	if len(proyectos) > 0 {
		cuerpo["projects"] = proyectos
	}
	if p.marcas["simular"] {
		cuerpo["dry_run"] = true
	}
	return enBloque(p, http.MethodPost, ruta, nil, cuerpo, func(r struct {
		Done []struct {
			Project string `json:"project"`
			URL     string `json:"url"`
		} `json:"done"`
		Unchanged []string `json:"unchanged"`
		Failed    []struct {
			Project string `json:"project"`
			Message string `json:"message"`
		} `json:"failed"`
		DryRun bool `json:"dry_run"`
	}) {
		hecho, fallo := p.tr("Hecho en"), p.tr("No se pudo en")
		if r.DryRun {
			p.di("Simulacro: no se cambió nada.")
			hecho, fallo = p.tr("Cambiaría en"), p.tr("Fallaría en")
		}
		for _, x := range r.Done {
			if x.URL != "" {
				p.di("%s %s. %s", hecho, linea(x.Project), linea(x.URL))
			} else {
				p.di("%s %s.", hecho, linea(x.Project))
			}
		}
		for _, x := range r.Unchanged {
			p.di("%s ya estaba así.", linea(x))
		}
		for _, x := range r.Failed {
			p.di("%s %s: %s", fallo, linea(x.Project), linea(x.Message))
		}
		if len(r.Done)+len(r.Unchanged)+len(r.Failed) == 0 {
			p.di("Ningún proyecto tiene un hito con ese título.")
		}
	})
}
