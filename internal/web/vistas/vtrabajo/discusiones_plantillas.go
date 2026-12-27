package vtrabajo

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"jighub/internal/community"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func (vm DiscussionFormVM) Template(category string) (community.DiscussionTemplate, bool) {
	i := slices.IndexFunc(vm.Templates, func(t community.DiscussionTemplate) bool { return t.Category == category })
	if i < 0 {
		return community.DiscussionTemplate{}, false
	}
	return vm.Templates[i], true
}

// HasTemplates dice si alguna de las categorías que se ofrecen tiene plantilla: solo entonces sale el botón de cargarla.
func (vm DiscussionFormVM) HasTemplates() bool {
	return slices.ContainsFunc(vm.Cats, func(c vbase.CatVM) bool { _, ok := vm.Template(c.Slug); return ok })
}

func normBody(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }

// untouched dice si el texto está vacío o es una de las plantillas tal cual.
func (vm DiscussionFormVM) untouched() bool {
	body := normBody(vm.Body)
	return body == "" || slices.ContainsFunc(vm.Templates, func(t community.DiscussionTemplate) bool { return normBody(t.Body) == body })
}

// preloadTemplate pone en un texto vacío la plantilla de la categoría elegida.
func (vm *DiscussionFormVM) PreloadTemplate() {
	t, ok := vm.Template(vm.Selected)
	if !ok {
		return
	}
	if normBody(vm.Body) == "" {
		vm.Body = t.Body
	}
	if normBody(vm.Body) == normBody(t.Body) {
		vm.TemplatePath, vm.TemplateFrom = t.Path, t.From
	}
}

// useTemplate pone la plantilla de la categoría elegida en un formulario que ya se envió. El texto solo se sustituye si está
// vacío o es una plantilla sin tocar; si tiene algo de quien escribe se queda, y la plantilla se enseña aparte.
func (vm *DiscussionFormVM) UseTemplate(ctx context.Context) {
	t, ok := vm.Template(vm.Selected)
	if vm.untouched() {
		vm.Body, vm.TemplatePath, vm.TemplateFrom = t.Body, t.Path, t.From
		if !ok {
			vm.TemplateNotice = textos.IssuesDDiscSinPlantilla.T(ctx)
		}
		return
	}
	if !ok {
		vm.TemplateNotice = textos.IssuesDDiscSinPlantillaIgual.T(ctx)
		return
	}
	vm.TemplateNotice = textos.IssuesDDiscTextoTuyo.T(ctx)
	vm.TemplateOffered = t.Body
}

// typed pone en el formulario lo que llegó en el envío.
func (vm *DiscussionFormVM) Typed(r *http.Request) {
	vm.Title, vm.Body, vm.Options = r.PostFormValue("titulo"), r.PostFormValue("texto"), r.PostFormValue("opciones")
	vm.Closes = r.PostFormValue("cierra")
	vm.Multiple = r.PostFormValue("varias") != ""
}
