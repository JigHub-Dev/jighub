package vtrabajo

import (
	"context"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"strings"
)

// issueHref es la dirección del issue `n` de ese proyecto.
func issueHref(ref *vbase.ProjectRef, slug string, n int) string {
	return vbase.LandBase(ref, slug) + "/issues/" + strconv.Itoa(n)
}

// itemLabel es cómo se escribe un issue desde la página: `#12`, o `otro#12`.
func itemLabel(slug string, n int) string { return slug + "#" + strconv.Itoa(n) }

// eventProject es el proyecto de otro land (o issue) que nombra un evento; vacío si es el mismo o se ocultó.
func eventProject(e conv.Event) string { return vbase.Str(e.Data["project"]) }

// eventHidden dice si el evento nombraba algo de un proyecto que quien mira no puede leer (issues.Service.Redact).
func eventHidden(e conv.Event) bool {
	b, _ := e.Data["hidden"].(bool)
	return b
}

// eventStrings lee una lista de textos de los datos de un evento (viene de JSON).
func eventStrings(v any) []string {
	var out []string
	switch l := v.(type) {
	case []string:
		return l
	case []any:
		for _, x := range l {
			if t, ok := x.(string); ok {
				out = append(out, t)
			}
		}
	}
	return out
}

// releasedText escribe las relaciones que una transferencia soltó, con los números del proyecto de origen.
func releasedText(ctx context.Context, project string, v any) string {
	list, _ := v.([]any)
	var out []string
	for _, x := range list {
		m, _ := x.(map[string]any)
		n := int(vbase.EventUint(m["n"]))
		what := map[string]string{"parent": textos.IssuesNSueltaPadre.T(ctx), "child": textos.IssuesNSueltaSub.T(ctx), "blocked_by": textos.IssuesNSueltaBloqueadoPor.T(ctx), "blocks": textos.IssuesNSueltaBloqueaA.T(ctx)}[vbase.Str(m["rel"])]
		if n == 0 || what == "" {
			continue
		}
		out = append(out, what+" "+itemLabel(project, n))
	}
	return strings.Join(out, ", ")
}

// revertLabel nombra el land que revirtió a otro: el número, de este proyecto o del otro; sin nombre si no se puede leer.
func revertLabel(ctx context.Context, l issues.LandLink) string {
	if l.Hidden {
		return textos.IssuesNCambioPosterior.T(ctx)
	}
	return vbase.LandLabel(l.Project, l.RevertedBy)
}

// visibilityName es la visibilidad de un proyecto en palabras, en el idioma de quien mira.
func visibilityName(ctx context.Context, v string) string {
	switch v {
	case "public":
		return textos.IssuesNVisPublico.T(ctx)
	case "private":
		return textos.IssuesNVisPrivado.T(ctx)
	}
	return v
}

// visibilityEs es visibilityName en español, para quien todavía no pasa el idioma.
func visibilityEs(v string) string {
	return visibilityName(idioma.Con(context.Background(), string(idioma.ES)), v)
}

// transferOriginal es lo que se añade al enlace de un evento de transferencia: el del issue de origen necesita `?original`, porque
// su dirección redirige al nuevo.
func transferOriginal(e conv.Event) string {
	if e.Kind == "transferred_in" {
		return "?original"
	}
	return ""
}
