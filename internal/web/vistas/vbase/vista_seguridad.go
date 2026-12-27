package vbase

import (
	"cmp"
	"context"
	"strconv"
	"strings"

	"jighub/internal/estadoseg"
	"jighub/internal/textos"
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
func securityCountText(ctx context.Context, c estadoseg.SecurityCounts) string {
	if c.Total == 0 {
		return "0"
	}
	var parts []string
	for _, x := range []struct {
		N     int    `json:"-"`
		Label string `json:"-"`
	}{{c.Critical, textos.CodigoAnalisisCriticos.T(ctx)}, {c.High, textos.CodigoAnalisisAltos.T(ctx)}, {c.Medium, textos.CodigoAnalisisMedios.T(ctx)}, {c.Low, textos.CodigoAnalisisBajos.T(ctx)}, {c.Unknown, textos.CodigoAnalisisSinClasificar.T(ctx)}} {
		if x.N > 0 {
			parts = append(parts, strconv.Itoa(x.N)+" "+x.Label)
		}
	}
	return strconv.Itoa(c.Total) + " (" + strings.Join(parts, ", ") + ")"
}

// securityDepsText no da por bueno un cero de dependencias que aún no se leyeron.
func securityDepsText(ctx context.Context, p estadoseg.ProjectSecurity) string {
	if p.Checked != nil && !*p.Checked && p.Dependencies.Total == 0 {
		return textos.CodigoAnalisisSinRevisarAun.T(ctx)
	}
	return securityCountText(ctx, *p.Dependencies)
}

func securitySecretsText(ctx context.Context, n estadoseg.SecuritySecrets) string {
	if !n.Detecting && n.Open == 0 && n.Held == 0 {
		return textos.CodigoAnalisisRevisionApagada.T(ctx)
	}
	out := textos.CodigoAnalisisAbiertasRet.T(ctx, n.Open, n.Held)
	if !n.Detecting {
		out += textos.CodigoAnalisisApagadaPar.T(ctx)
	}
	return out
}
