package vbase

import (
	"context"
	"strings"

	"jighub/internal/copiarajustes"
	"jighub/internal/idioma"
	"jighub/internal/secciones"
	"jighub/internal/textos"
)

// CopyChoice es una casilla o una opción del formulario.
type CopyChoice struct {
	Value   string
	Label   string
	Checked bool
}

// CopySettingsVM es la pantalla.
type CopySettingsVM struct {
	OrgVM
	Sources []CopyChoice
	Targets []CopyChoice
	Kinds   []CopyChoice
	Max     int
	Report  *copiarajustes.Report // nil: todavía no se pidió nada
	Problem string
}

// sectionName es el nombre de una sección en el idioma de quien mira.
func sectionName(ctx context.Context, s secciones.Section) string {
	if s == secciones.Discussions {
		return textos.ProyectoAjustesDiscusiones.T(ctx)
	}
	return s.Name()
}

var copyKindTexts = map[copiarajustes.Kind]idioma.Texto{
	copiarajustes.Labels: textos.ProyectoAjustesCopEtiquetas, copiarajustes.Sections: textos.ProyectoAjustesCopSecciones,
	copiarajustes.Autolinks: textos.ProyectoAjustesCopReferencias, copiarajustes.Properties: textos.ProyectoAjustesCopPropiedades,
	copiarajustes.Participation: textos.ProyectoAjustesCopTopesAbiertos, copiarajustes.Categories: textos.ProyectoAjustesCopCategorias,
	copiarajustes.Milestones: textos.ProyectoAjustesCopHitos, copiarajustes.Reviews: textos.ProyectoAjustesCopReglasRevision,
	copiarajustes.Automations: textos.ProyectoAjustesCopAutomatizaciones, copiarajustes.QueueLimits: textos.ProyectoAjustesCopColaTopes,
	copiarajustes.QueueClash: textos.ProyectoAjustesCopColaChoque, copiarajustes.QuestionLimits: textos.ProyectoAjustesCopPreguntas,
	copiarajustes.StallAlerts: textos.ProyectoAjustesCopAtasco,
}

// CopyKindName es cómo se llama en pantalla un ajuste que se copia.
func CopyKindName(ctx context.Context, k copiarajustes.Kind) string {
	if name, ok := copyKindTexts[k]; ok {
		return name.T(ctx)
	}
	return k.Name()
}

// copySummary es copiarajustes.Result.Summary en el idioma de quien mira.
func copySummary(ctx context.Context, x copiarajustes.Result, applied bool) string {
	done := textos.ProyectoAjustesCopPorCopiar
	if applied {
		done = textos.ProyectoAjustesCopCopiados
	}
	var all []string
	for _, p := range x.Parts {
		var n []string
		if p.Changed > 0 {
			n = append(n, done.T(ctx, p.Changed))
		}
		if p.Skipped > 0 {
			n = append(n, textos.ProyectoAjustesCopDejados.T(ctx, p.Skipped))
		}
		if p.Failed > 0 {
			n = append(n, textos.ProyectoAjustesCopFallidos.T(ctx, p.Failed))
		}
		all = append(all, CopyKindName(ctx, p.Kind)+": "+strings.Join(n, ", "))
	}
	return strings.Join(all, "; ")
}

// sectionNames nombra esas secciones, en una línea.
func sectionNames(ctx context.Context, list []secciones.Section) string {
	names := make([]string, len(list))
	for i, sec := range list {
		names[i] = sectionName(ctx, sec)
	}
	return strings.Join(names, ", ")
}
