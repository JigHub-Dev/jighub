package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/a-h/templ"

	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// Ayudas de la página «issue nuevo» para las plantillas con formulario (internal/issues/forms.go).

func fieldDOM(f issues.Field) string  { return "campo-" + f.ID }
func fieldName(f issues.Field) string { return "campo_" + f.ID }

// postedAnswers son las respuestas que llegaron para los campos de la plantilla.
func postedAnswers(t issues.Template, form url.Values) issues.Answers {
	a := issues.Answers{}
	for _, f := range t.Fields {
		if f.Answerable() {
			a[f.ID] = form[fieldName(f)]
		}
	}
	return a
}

// issueFormPreview pinta la descripción que saldría del formulario y lo que aún falta. No guarda nada.
func (s *Server) issueFormPreview(w http.ResponseWriter, r *http.Request, ref ProjectRef, _ store.User) {
	ctx := r.Context()
	// PostFormValue: `plantilla` y las respuestas son las del cuerpo, no las de la dirección.
	t, ok := issues.FindTemplate(s.catalogFor(ctx, ref).Templates, r.PostFormValue("plantilla"))
	var pending []ui.FormError
	var html string
	if ok && t.Form {
		body, errs := t.Draft(postedAnswers(t, r.PostForm))
		pending = formErrors(IssueNewVM{Chosen: &t, Errors: errs})
		if body != "" {
			html = s.conv.RenderMarkdown(ctx, convProject(ref), body)
		}
	} else {
		pending = []ui.FormError{{Message: "Esta plantilla ya no tiene formulario. Copia lo escrito y vuelve a elegirla."}}
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, issueFormPreviewView(pending, html))
}

// answerText es lo escrito en un campo de texto.
func answerText(vm IssueNewVM, f issues.Field) string {
	return strings.Join(vm.Answers[f.ID], "\n")
}

// answerHas dice si la opción está elegida o marcada.
func answerHas(vm IssueNewVM, f issues.Field, opt string) bool {
	for _, v := range vm.Answers[f.ID] {
		if v == opt {
			return true
		}
	}
	return false
}

func fieldProps(vm IssueNewVM, f issues.Field) ui.FieldProps {
	return ui.FieldProps{ID: fieldDOM(f), Name: fieldName(f), Label: f.Label, Hint: f.Description, Error: vm.Errors[f.ID],
		Placeholder: f.Placeholder, Required: f.Required, Optional: !f.Required, Value: answerText(vm, f)}
}

// firstErrorField es el id del primer campo con error (recibe el foco al volver a pintar).
func firstErrorField(vm IssueNewVM) string {
	if vm.Chosen == nil {
		return ""
	}
	for _, f := range vm.Chosen.Fields {
		if vm.Errors[f.ID] != "" {
			return fieldDOM(f)
		}
	}
	return ""
}

// formErrors es el resumen de errores, en el orden del formulario, con enlace a cada campo.
func formErrors(vm IssueNewVM) []ui.FormError {
	var out []ui.FormError
	if vm.TitleError != "" {
		out = append(out, ui.FormError{FieldID: "iss-titulo", Message: "Título: " + vm.TitleError})
	}
	if vm.Chosen != nil {
		for _, f := range vm.Chosen.Fields {
			if msg := vm.Errors[f.ID]; msg != "" {
				out = append(out, ui.FormError{FieldID: fieldDOM(f), Message: f.Label + ": " + msg})
			}
		}
	}
	if msg := vm.Errors[""]; msg != "" {
		out = append(out, ui.FormError{Message: msg})
	}
	return out
}

// selectAttrs son los atributos del <select> de un dropdown.
func selectAttrs(vm IssueNewVM, f issues.Field) templ.Attributes {
	a := templ.Attributes{"id": fieldDOM(f), "name": fieldName(f)}
	if f.Required {
		a["required"] = true
	}
	if f.Multiple {
		a["multiple"] = true
		a["size"] = strconv.Itoa(min(len(f.Options), 6))
	}
	var ids []string
	if f.Description != "" {
		ids = append(ids, fieldDOM(f)+"-ayuda")
	}
	if vm.Errors[f.ID] != "" {
		a["aria-invalid"] = "true"
		ids = append(ids, fieldDOM(f)+"-error")
	}
	if len(ids) > 0 {
		a["aria-describedby"] = strings.Join(ids, " ")
	}
	return a
}

// checksAttrs son los atributos del grupo de casillas: lo que lo describe y si tiene error.
func checksAttrs(vm IssueNewVM, f issues.Field) templ.Attributes {
	a := templ.Attributes{}
	var ids []string
	if f.Description != "" {
		ids = append(ids, fieldDOM(f)+"-ayuda")
	}
	if vm.Errors[f.ID] != "" {
		ids = append(ids, fieldDOM(f)+"-error")
		a["aria-invalid"] = "true"
	}
	if len(ids) > 0 {
		a["aria-describedby"] = strings.Join(ids, " ")
	}
	return a
}

// titleAttrs marca el título con su error.
func titleAttrs(vm IssueNewVM) templ.Attributes {
	if vm.TitleError == "" {
		return templ.Attributes{}
	}
	return templ.Attributes{"aria-invalid": "true", "aria-describedby": "iss-titulo-error"}
}

// linkAbout es la descripción de un enlace de contacto con su dominio, para saber adónde lleva antes de abrirlo.
func linkAbout(l issues.ContactLink) string {
	host := l.URL
	if u, err := url.Parse(l.URL); err == nil {
		host = u.Host
	}
	if l.About == "" {
		return host
	}
	return l.About + " · " + host
}
