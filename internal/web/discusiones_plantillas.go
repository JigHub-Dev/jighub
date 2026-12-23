package web

// Plantillas de discusión por categoría (community.DiscussionTemplates): cuál precarga el texto, el cambio de categoría sin
// pisar lo escrito y el formulario que vuelve entero tras un envío que no pasó.

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/community"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/tope"
)

type discTemplates struct {
	list     []community.DiscussionTemplate
	warnings []issues.Warning
}

// discussionTemplates lee las plantillas de la punta del tronco. Si no se puede saber cuáles hay, no hay ninguna: nunca impide
// abrir la discusión.
func (s *Server) discussionTemplates(ctx context.Context, ref ProjectRef) discTemplates {
	p := ref.Project
	ix, _ := s.q.GetIndexState(ctx, p.ID)
	key := "disctpl:" + jigKey(p) + ":" + strconv.FormatInt(ix.TouchTip, 10)
	out, _ := memo(s.cache, key, time.Minute, func() (discTemplates, error) {
		root, err := s.com.RootFiles(ctx, p.ID)
		if err != nil {
			return discTemplates{}, err
		}
		list, warnings := community.DiscussionTemplates(root, func(path string) (string, bool) {
			b, _, err := s.jd.ReadFile(ctx, p.JigdProject, 0, path, issues.MaxTemplateFile)
			if err != nil || !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
				return "", false
			}
			return string(b), true
		})
		return discTemplates{list: list, warnings: warnings}, nil
	})
	return out
}

func (vm DiscussionFormVM) template(category string) (community.DiscussionTemplate, bool) {
	i := slices.IndexFunc(vm.Templates, func(t community.DiscussionTemplate) bool { return t.Category == category })
	if i < 0 {
		return community.DiscussionTemplate{}, false
	}
	return vm.Templates[i], true
}

// HasTemplates dice si alguna de las categorías que se ofrecen tiene plantilla: solo entonces sale el botón de cargarla.
func (vm DiscussionFormVM) HasTemplates() bool {
	return slices.ContainsFunc(vm.Cats, func(c CatVM) bool { _, ok := vm.template(c.Slug); return ok })
}

func normBody(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }

// untouched dice si el texto está vacío o es una de las plantillas tal cual.
func (vm DiscussionFormVM) untouched() bool {
	body := normBody(vm.Body)
	return body == "" || slices.ContainsFunc(vm.Templates, func(t community.DiscussionTemplate) bool { return normBody(t.Body) == body })
}

// preloadTemplate pone en un texto vacío la plantilla de la categoría elegida.
func (vm *DiscussionFormVM) preloadTemplate() {
	t, ok := vm.template(vm.Selected)
	if !ok {
		return
	}
	if normBody(vm.Body) == "" {
		vm.Body = t.Body
	}
	if normBody(vm.Body) == normBody(t.Body) {
		vm.TemplatePath = t.Path
	}
}

// useTemplate pone la plantilla de la categoría elegida en un formulario que ya se envió. El texto solo se sustituye si está
// vacío o es una plantilla sin tocar; si tiene algo de quien escribe se queda, y la plantilla se enseña aparte.
func (vm *DiscussionFormVM) useTemplate() {
	t, ok := vm.template(vm.Selected)
	if vm.untouched() {
		vm.Body, vm.TemplatePath = t.Body, t.Path
		if !ok {
			vm.TemplateNotice = "Esta categoría no tiene plantilla."
		}
		return
	}
	if !ok {
		vm.TemplateNotice = "Esta categoría no tiene plantilla. Tu texto sigue como estaba."
		return
	}
	vm.TemplateNotice = "El texto tiene cosas tuyas y no se cambió."
	vm.TemplateOffered = t.Body
}

// typed pone en el formulario lo que llegó en el envío.
func (vm *DiscussionFormVM) typed(r *http.Request) {
	vm.Title, vm.Body, vm.Options = r.PostFormValue("titulo"), r.PostFormValue("texto"), r.PostFormValue("opciones")
	vm.Closes = r.PostFormValue("cierra")
	vm.Multiple = r.PostFormValue("varias") != ""
}

// discussionFormFail responde a un envío que no abrió nada. Lo que la persona puede arreglar vuelve a pintar el formulario con
// todo lo escrito: sin JavaScript, una redirección lo perdería. Un fallo nuestro sigue por finish.
func (s *Server) discussionFormFail(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, err error) {
	if !isUserFacing(err) && tope.RetryIn(err) <= 0 {
		s.finish(w, r, ref.Base()+"/discusiones/nueva", err, "")
		return
	}
	vm := s.discussionFormVM(w, r, ref, &u, formVal(r, "categoria"))
	vm.typed(r)
	vm.Alert = capitalize(err.Error())
	vm.preloadTemplate()
	s.render(w, r, limitStatus(w, r, err, http.StatusUnprocessableEntity), discussionFormView(vm))
}
