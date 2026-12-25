package terminal

// «jh seguridad estado»: avisos de dependencias, hallazgos, claves y SECURITY.md de un proyecto o de los de una organización
// (internal/api/vista_seguridad.go).

import (
	"net/url"
	"strconv"
	"strings"
)

func ordenesVistaSeguridad() []orden {
	return []orden{
		{ruta: "seguridad estado", args: "<org/proyecto|org>", opts: "[--csv] " + optPagina, n: 1, valores: paginadas, marcas: []string{"csv"}, hacer: (*peticion).seguridadEstado,
			ayuda: "Avisos de dependencias y hallazgos de seguridad abiertos por gravedad, claves abiertas y retenidas, y si hay SECURITY.md.\nCon solo la organización, sus proyectos en los que puedes entrar cambios. Sin poder entrar cambios en un proyecto solo sale la política. Con --csv sale en CSV, la organización entera."},
	}
}

type cuentasSeguridad struct {
	Total    int `json:"total"`
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
	Unknown  int `json:"unknown"`
}

func (c cuentasSeguridad) enTexto() string {
	if c.Total == 0 {
		return "0"
	}
	var out []string
	for _, x := range []struct {
		n      int
		nombre string
	}{{c.Critical, "críticos"}, {c.High, "altos"}, {c.Medium, "medios"}, {c.Low, "bajos"}, {c.Unknown, "sin clasificar"}} {
		if x.n > 0 {
			out = append(out, strconv.Itoa(x.n)+" "+x.nombre)
		}
	}
	return strconv.Itoa(c.Total) + " (" + strings.Join(out, ", ") + ")"
}

type estadoSeguridad struct {
	Project      string            `json:"project"`
	Detail       bool              `json:"detail"`
	Dependencies *cuentasSeguridad `json:"dependency_alerts"`
	Findings     *cuentasSeguridad `json:"security_findings"`
	Checked      *bool             `json:"dependencies_checked"`
	Analyzed     *bool             `json:"security_analyzed"`
	Secrets      *struct {
		Open      int  `json:"open"`
		Held      int  `json:"held"`
		Detecting bool `json:"detecting"`
	} `json:"secrets"`
	Policy *struct {
		Present bool   `json:"present"`
		Path    string `json:"path"`
		From    string `json:"from"`
	} `json:"policy"`
}

func (p *peticion) pintaEstadoSeguridad(x estadoSeguridad) {
	p.di("%s", linea(x.Project))
	if d := x.Dependencies; d != nil {
		if x.Checked != nil && !*x.Checked && d.Total == 0 {
			p.di("  Avisos de dependencias: sin leer todavía")
		} else {
			p.di("  Avisos de dependencias: %s", d.enTexto())
		}
	}
	if h := x.Findings; h != nil {
		if x.Analyzed != nil && !*x.Analyzed {
			p.di("  Hallazgos de seguridad: sin ningún análisis enviado")
		} else {
			p.di("  Hallazgos de seguridad: %s", h.enTexto())
		}
	}
	if s := x.Secrets; s != nil {
		p.di("  Claves abiertas: %d. Retenidas: %d.", s.Open, s.Held)
		if !s.Detecting {
			p.di("  La revisión de claves está apagada en este proyecto (se enciende con «clave-filtrada ajustes --buscar si»).")
		}
	}
	switch pol := x.Policy; {
	case pol == nil:
	case !pol.Present:
		p.di("  SECURITY.md: no tiene")
	case pol.From != "":
		p.di("  SECURITY.md: %s (de %s)", linea(pol.Path), linea(pol.From))
	default:
		p.di("  SECURITY.md: %s", linea(pol.Path))
	}
	if !x.Detail {
		p.di("  Avisos, hallazgos y claves los ve quien puede entrar cambios.")
	}
}

// siguienteSeguridad dice con qué orden se ve el detalle de cada cosa abierta de un proyecto.
func (p *peticion) siguienteSeguridad(x estadoSeguridad) {
	nombre := linea(x.Project)
	if d := x.Dependencies; d != nil && d.Total > 0 {
		p.di("Ver los avisos: «dependencias %s»", nombre)
	}
	if h := x.Findings; h != nil && h.Total > 0 {
		p.di("Ver los hallazgos: «analisis resultados %s --seguridad»", nombre)
	}
	if s := x.Secrets; s != nil && s.Open+s.Held > 0 {
		p.di("Ver las claves (sin su valor): «claves-filtradas %s»", nombre)
	}
}

// seguridadCSV escribe tal cual el CSV de la API.
func (p *peticion) seguridadCSV() error {
	var ruta string
	var err error
	if strings.Contains(p.args[0], "/") {
		ruta, err = p.proyecto(0)
		ruta += "/security-overview"
	} else {
		ruta, err = p.rutaOrg("/security-overview")
	}
	if err != nil {
		return err
	}
	return p.respuestaCSV(ruta, url.Values{})
}

func (p *peticion) seguridadEstado() error {
	if p.marcas["csv"] {
		return p.seguridadCSV()
	}
	if strings.Contains(p.args[0], "/") {
		base, err := p.proyecto(0)
		if err != nil {
			return err
		}
		return leer(p, base+"/security-overview", nil, func(x estadoSeguridad) {
			p.pintaEstadoSeguridad(x)
			p.siguienteSeguridad(x)
		})
	}
	ruta, err := p.rutaOrg("/security-overview")
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta, q, "No hay proyectos en los que puedas entrar cambios.", p.pintaEstadoSeguridad)
}
