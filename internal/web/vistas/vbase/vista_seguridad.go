package vbase

import (
	"cmp"
	"jighub/internal/estadoseg"
	"strconv"
	"strings"
)

// SecurityOverviewVM es el dato de la página de un proyecto.
type SecurityOverviewVM struct {
	Page
	State estadoseg.ProjectSecurity
}

// OrgSecurityOverviewVM es el dato de la página de una organización.
type OrgSecurityOverviewVM struct {
	Page
	Slug, Name string
	Rows       []estadoseg.ProjectSecurity
	Omitted    bool // hay más proyectos de los que se pintan; la descarga los lleva todos
}

// securityPolicyHref es el archivo de la política: en el proyecto de donde sale.
func securityPolicyHref(project string, p estadoseg.SecurityPolicyFile) string {
	return "/" + cmp.Or(p.From, project) + "/archivo/" + p.Path
}

// securityCountText escribe los abiertos de una fila: «3 (1 críticos, 2 altos)».
func securityCountText(c estadoseg.SecurityCounts) string {
	if c.Total == 0 {
		return "0"
	}
	var parts []string
	for _, x := range []struct {
		N     int    `json:"-"`
		Label string `json:"-"`
	}{{c.Critical, "críticos"}, {c.High, "altos"}, {c.Medium, "medios"}, {c.Low, "bajos"}, {c.Unknown, "sin clasificar"}} {
		if x.N > 0 {
			parts = append(parts, strconv.Itoa(x.N)+" "+x.Label)
		}
	}
	return strconv.Itoa(c.Total) + " (" + strings.Join(parts, ", ") + ")"
}

// securityDepsText no da por bueno un cero de dependencias que aún no se leyeron.
func securityDepsText(p estadoseg.ProjectSecurity) string {
	if p.Checked != nil && !*p.Checked && p.Dependencies.Total == 0 {
		return "Sin leer todavía"
	}
	return securityCountText(*p.Dependencies)
}

func securitySecretsText(n estadoseg.SecuritySecrets) string {
	if !n.Detecting && n.Open == 0 && n.Held == 0 {
		return "Revisión apagada: no se buscan"
	}
	out := strconv.Itoa(n.Open) + " abiertas, " + strconv.Itoa(n.Held) + " retenidas"
	if !n.Detecting {
		out += " (revisión apagada)"
	}
	return out
}
