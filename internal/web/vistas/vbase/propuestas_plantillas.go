package vbase

import (
	"context"
	"jighub/internal/community"
	"jighub/internal/textos"
	"slices"
	"strings"
)

func (vm *PropFormVM) Template(slug string) (community.ProposalTemplate, bool) {
	i := slices.IndexFunc(vm.Templates, func(t community.ProposalTemplate) bool { return t.Slug == slug })
	if i < 0 {
		return community.ProposalTemplate{}, false
	}
	return vm.Templates[i], true
}

// HasTemplateChoice dice si hay algo que elegir: con solo la de siempre, el formulario la precarga y ya.
func (vm PropFormVM) HasTemplateChoice() bool {
	return vm.Update == nil && slices.ContainsFunc(vm.Templates, func(t community.ProposalTemplate) bool { return t.Slug != community.DefaultProposalTemplate })
}

// preloadTemplate pone en un formulario nuevo la plantilla pedida en la dirección (`?plantilla=`) o, sin pedir ninguna, la del
// proyecto.
func (vm *PropFormVM) PreloadTemplate(ctx context.Context, asked string) {
	vm.TemplateSlug = community.NoProposalTemplate
	if asked == community.NoProposalTemplate {
		return
	}
	t, ok := vm.Template(asked)
	if !ok {
		if asked != "" {
			if r := []rune(asked); len(r) > 80 {
				asked = string(r[:80]) + "…"
			}
			vm.TemplateNotice = textos.RevisionPropuestasSinEsaPlantilla.T(ctx, asked)
		}
		t, ok = vm.Template(community.DefaultProposalTemplate)
	}
	if ok && vm.Body == "" {
		vm.Body, vm.TemplatePath, vm.TemplateFrom, vm.TemplateSlug = t.Body, t.Path, t.From, t.Slug
	}
}

// useTemplate cambia de plantilla en un formulario que ya se envió. La descripción solo se sustituye si está vacía o es una de
// las plantillas sin tocar; si tiene texto de quien propone se queda, y la plantilla pedida se enseña aparte.
func (vm *PropFormVM) UseTemplate(ctx context.Context, asked string) {
	vm.TemplateSlug = asked
	var t community.ProposalTemplate
	if asked != community.NoProposalTemplate {
		var ok bool
		if t, ok = vm.Template(asked); !ok {
			vm.TemplateNotice = textos.RevisionPropuestasPlantillaYaNoEsta.T(ctx)
			return
		}
	}
	norm := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
	body := norm(vm.Body)
	if body == "" || slices.ContainsFunc(vm.Templates, func(x community.ProposalTemplate) bool { return norm(x.Body) == body }) {
		vm.Body, vm.TemplatePath, vm.TemplateFrom = t.Body, t.Path, t.From
		return
	}
	if asked == community.NoProposalTemplate {
		vm.TemplateNotice = textos.RevisionPropuestasDescripcionSeQueda.T(ctx)
		return
	}
	vm.TemplateNotice = textos.RevisionPropuestasDescripcionTuya.T(ctx)
	vm.TemplateOffered = t.Body
}
