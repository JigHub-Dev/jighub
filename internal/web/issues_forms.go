package web

import (
	"net/http"
	"net/url"

	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

// Ayudas de la página «issue nuevo» para las plantillas con formulario (internal/issues/forms.go).

// postedAnswers son las respuestas que llegaron para los campos de la plantilla.
func postedAnswers(t issues.Template, form url.Values) issues.Answers {
	a := issues.Answers{}
	for _, f := range t.Fields {
		if f.Answerable() {
			a[f.ID] = form[vtrabajo.FieldName(f)]
		}
	}
	return a
}

// issueFormPreview pinta la descripción que saldría del formulario y lo que aún falta. No guarda nada.
func (s *Server) issueFormPreview(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	// PostFormValue: `plantilla` y las respuestas son las del cuerpo, no las de la dirección.
	t, ok := issues.FindTemplate(s.catalogFor(ctx, ref, &u).Templates, r.PostFormValue("plantilla"))
	var pending []ui.FormError
	var html string
	if ok && t.Form {
		body, errs := t.Draft(postedAnswers(t, r.PostForm))
		pending = vtrabajo.FormErrors(vtrabajo.IssueNewVM{Chosen: &t, Errors: errs})
		if body != "" {
			html = s.conv.RenderMarkdown(ctx, convProject(ref), body)
		}
	} else {
		pending = []ui.FormError{{Message: "Esta plantilla ya no tiene formulario. Copia lo escrito y vuelve a elegirla."}}
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, vtrabajo.IssueFormPreviewView(pending, html))
}
