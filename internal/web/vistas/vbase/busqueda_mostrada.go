package vbase

import (
	"context"
	"regexp"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// La búsqueda se guarda y se enlaza en su forma canónica, que está en español. En inglés, la caja enseña los mismos
// calificadores en inglés, que el lector también entiende.
var (
	clavesEnIngles = map[string]string{"tipo": "type", "columna": "status", "estimacion": "estimate", "vence": "due", "etiqueta": "label",
		"agente": "agent", "asignado": "assignee", "hito": "milestone", "padre": "parent", "hijos": "children", "sin": "no",
		"bloqueado": "blocked", "bloquea": "blocking", "cola": "queued", "respuesta": "response", "autor": "author",
		"creado": "created", "actualizado": "updated", "cerrado": "closed", "menciona": "mentions", "comenta": "commenter",
		"participa": "involves", "proyecto": "project", "motivo": "reason", "orden": "sort"}
	valoresEnIngles = map[string]string{
		"is:vencido": "is:overdue", "is:agente": "is:agent", "is:persona": "is:person", "is:fijado": "is:pinned", "is:aceptado": "is:accepted",
		"sin:estimacion": "no:estimate", "sin:vencimiento": "no:due", "no:etiqueta": "no:label", "sin:padre": "no:parent",
		"sin:hijos": "no:children", "sin:respuesta": "no:response", "respuesta:del-autor": "response:author", "hijos:hechos": "children:done",
		"asignado:ninguno": "no:assignee", "hito:ninguno": "no:milestone", "tipo:ninguno": "no:type",
		"bloqueado:si": "blocked:yes", "bloquea:si": "blocking:yes", "cola:si": "queued:yes",
		"orden:antiguos": "sort:oldest", "orden:actualizados": "sort:updated", "orden:comentados": "sort:comments",
		"orden:estimacion": "sort:estimate", "orden:vence": "sort:due",
		`motivo:resuelto`: "reason:resolved", `motivo:"no se hará"`: "reason:not_planned", "motivo:duplicado": "reason:duplicate",
		"asignado:yo": "assignee:me", "autor:yo": "author:me", "-asignado:yo": "-assignee:me", "-autor:yo": "-author:me"}
	calificador = regexp.MustCompile(`(?:[^\s"]|"(?:[^"\\]|\\.)*")+`)
	// nombreDeLista es cada nombre de una lista como `a,"b c"`.
	nombreDeLista = regexp.MustCompile(`"[^"]*"|[^,"]+`)
)

// QueryShown es la búsqueda canónica q tal como se enseña a quien mira.
func QueryShown(ctx context.Context, q string) string {
	if idioma.Actual(ctx) != idioma.EN {
		return q
	}
	return calificador.ReplaceAllStringFunc(q, func(tok string) string {
		if v, ok := valoresEnIngles[tok]; ok {
			return v
		}
		k, v, ok := strings.Cut(tok, ":")
		neg := ""
		if strings.HasPrefix(k, "-") {
			neg, k = "-", k[1:]
		}
		if en, hay := clavesEnIngles[k]; ok && hay && v != "" {
			if k == "etiqueta" {
				v = etiquetasMostradas(ctx, v)
			}
			return neg + en + ":" + v
		}
		return tok
	})
}

// etiquetasMostradas pone en v las de fábrica como se enseñan en las etiquetas; la búsqueda las encuentra igual.
func etiquetasMostradas(ctx context.Context, v string) string {
	return nombreDeLista.ReplaceAllStringFunc(v, func(item string) string {
		name := strings.Trim(item, `"`)
		shown := textos.NombreEtiqueta(ctx, name)
		switch {
		case shown == name:
			return item
		case strings.ContainsRune(shown, ' '):
			return `"` + shown + `"`
		}
		return shown
	})
}
