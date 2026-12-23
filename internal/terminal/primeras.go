package terminal

// ---- primeras contribuciones en espera (internal/api/primeras.go) ----

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"
)

func ordenesPrimeras() []orden {
	const persona = " Solo una persona: un agente no modera."
	return []orden{
		{ruta: "primeras aprobar", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).primerasAprobar, // antes que «primeras»
			ayuda: "Publica lo que esperaba, firmado por quien lo escribió." + persona},
		{ruta: "primeras rechazar", args: "<org/proyecto> <id>", opts: "[--motivo T]", n: 2, valores: []string{"motivo"}, hacer: (*peticion).primerasRechazar,
			ayuda: "Rechaza lo que esperaba: no se publica ni se borra." + persona},
		{ruta: "primeras retener", args: "<org/proyecto> <si|no>", n: 2, hacer: (*peticion).primerasRetener,
			ayuda: "Pone o quita que la primera contribución de cada quien espere aprobación. Apagado por omisión." + persona},
		{ruta: "organizacion primeras", args: "<organización>", opts: "[--retener si|no]", n: 1, valores: []string{"retener"}, hacer: (*peticion).orgPrimeras,
			ayuda: "Si la organización retiene las primeras contribuciones en todos sus proyectos; con --retener, lo cambia." + persona + "\n" + pideOrgDefaults},
		{ruta: "primeras", args: "<org/proyecto>", n: 1, hacer: (*peticion).primeras,
			ayuda: "Lo que está en espera por ser de quien nunca había participado: quien mantiene (o un token que cambia los ajustes) ve todo; los demás, lo suyo."},
	}
}

func (p *peticion) primeras() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, ruta+"/held", url.Values{"state": {"pending"}}, nil, func(l struct {
		Enabled bool `json:"enabled"`
		FromOrg bool `json:"from_org"`
		Items   []struct {
			ID     string `json:"id"`
			Author struct {
				Handle string `json:"handle"`
			} `json:"author"`
			Where   string `json:"where"`
			Title   string `json:"title"`
			Body    string `json:"body"`
			Changes []struct {
				Path string `json:"path"`
				Op   string `json:"op"`
				Diff string `json:"diff"`
			} `json:"changes"`
		} `json:"items"`
	}) {
		if !l.Enabled {
			p.di("Este proyecto no retiene las primeras contribuciones.")
		}
		if l.FromOrg {
			p.di("La retención la pone la organización, para todos sus proyectos.")
		}
		if len(l.Items) == 0 {
			p.di("No hay nada en espera.")
		}
		for _, x := range l.Items {
			p.di("%s  @%s  %s", linea(x.ID), linea(x.Author.Handle), linea(x.Where))
			if x.Title != "" {
				p.di("  %s", linea(x.Title))
			}
			for _, t := range strings.Split(strings.TrimSpace(x.Body), "\n") {
				p.di("  | %s", linea(t))
			}
			for _, c := range x.Changes {
				p.di("  %s %s", linea(c.Op), linea(c.Path))
				for _, t := range strings.Split(strings.TrimRight(c.Diff, "\n"), "\n") {
					if t != "" {
						p.di("    %s", linea(t))
					}
				}
			}
		}
	})
}

func (p *peticion) primerasID() (string, error) {
	ruta, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	id, err := uuid.Parse(p.args[1])
	if err != nil {
		return "", uso("El id es el que enseña «primeras».")
	}
	return ruta + "/held/" + id.String(), nil
}

func (p *peticion) primerasAprobar() error {
	ruta, err := p.primerasID()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/approve", nil, nil, func(r struct {
		URL string `json:"url"`
	}) {
		p.di("Publicado: %s", linea(r.URL))
	})
}

func (p *peticion) primerasRechazar() error {
	ruta, err := p.primerasID()
	if err != nil {
		return err
	}
	cuerpo := map[string]string{"note": p.valores["motivo"]}
	return hecho(p, http.MethodPost, ruta+"/reject", nil, cuerpo, func(struct{}) { p.di("Rechazado. No se publica y no se borra.") })
}

func (p *peticion) primerasRetener() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	var on bool
	switch p.args[1] {
	case "si":
		on = true
	case "no":
	default:
		return fallo(salidaUso, "Di «si» o «no».")
	}
	return hecho(p, http.MethodPut, ruta+"/held/settings", nil, map[string]bool{"enabled": on}, func(struct{}) {
		if on {
			p.di("%s retiene desde ahora las primeras contribuciones.", linea(p.args[0]))
			return
		}
		p.di("%s ya no retiene las primeras contribuciones.", linea(p.args[0]))
	})
}

func (p *peticion) orgPrimeras() error {
	base, err := p.orgBase()
	if err != nil {
		return err
	}
	pintar := func(x struct {
		Enabled bool `json:"enabled"`
	}) {
		if x.Enabled {
			p.di("%s retiene las primeras contribuciones en todos sus proyectos.", linea(p.args[0]))
			return
		}
		p.di("%s no retiene las primeras contribuciones; cada proyecto decide.", linea(p.args[0]))
	}
	switch v := p.valores["retener"]; v {
	case "":
		return leer(p, base+"/first-contributions", nil, pintar)
	case "si", "no":
		return hecho(p, http.MethodPut, base+"/first-contributions", nil, map[string]bool{"enabled": v == "si"}, pintar)
	}
	return fallo(salidaUso, "Di «si» o «no».")
}
