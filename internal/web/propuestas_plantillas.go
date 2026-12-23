package web

// Plantillas de propuesta en el formulario (community.ProposalTemplates): cuál precarga la descripción y el cambio de una a
// otra sin pisar lo que escribió quien propone.

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/community"
	"jighub/internal/store"
)

// proposalTemplates son las plantillas que valen en ref para quien mira: las suyas o, si no trae ninguna, las del proyecto
// `perfil` de su organización, siempre que lo pueda ver.
func (s *Server) proposalTemplates(ctx context.Context, ref ProjectRef, u *store.User, tip uint64) []community.ProposalTemplate {
	own := s.projectTemplates(ctx, ref, tip)
	if len(own) > 0 {
		return own
	}
	if info, err := s.rootInfoOf(ctx, ref.Project); err != nil || community.HasProposalTemplates(info.Root) {
		return own
	}
	profile, ok := s.profileSource(ctx, ref, u)
	if !ok {
		return own
	}
	return community.InheritedTemplates(s.projectTemplates(ctx, profile, 0), profile.Org.Slug+"/"+profile.Project.Slug)
}

// projectTemplates lee las plantillas de la punta del tronco de ref (tip 0: la que haya). Lo que no se puede leer no sale.
func (s *Server) projectTemplates(ctx context.Context, ref ProjectRef, tip uint64) []community.ProposalTemplate {
	p := ref.Project
	ix, _ := s.q.GetIndexState(ctx, p.ID)
	key := "proptpl:" + jigKey(p) + ":" + strconv.FormatUint(tip, 10) + ":" + strconv.FormatInt(ix.TouchTip, 10)
	list, _ := memo(s.cache, key, time.Minute, func() ([]community.ProposalTemplate, error) {
		root, err := s.com.RootFiles(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		return community.ProposalTemplates(root, func(path string) (string, bool) {
			b, _, err := s.jd.ReadFile(ctx, p.JigdProject, tip, path, community.MaxProposalTemplateBytes)
			if err != nil || !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
				return "", false
			}
			return strings.ReplaceAll(string(b), "\r\n", "\n"), true
		}), nil
	})
	return list
}

func (vm *PropFormVM) template(slug string) (community.ProposalTemplate, bool) {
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
func (vm *PropFormVM) preloadTemplate(asked string) {
	vm.TemplateSlug = community.NoProposalTemplate
	if asked == community.NoProposalTemplate {
		return
	}
	t, ok := vm.template(asked)
	if !ok {
		if asked != "" {
			if r := []rune(asked); len(r) > 80 {
				asked = string(r[:80]) + "…"
			}
			vm.TemplateNotice = "El proyecto no tiene la plantilla «" + asked + "»."
		}
		t, ok = vm.template(community.DefaultProposalTemplate)
	}
	if ok && vm.Body == "" {
		vm.Body, vm.TemplatePath, vm.TemplateFrom, vm.TemplateSlug = t.Body, t.Path, t.From, t.Slug
	}
}

// useTemplate cambia de plantilla en un formulario que ya se envió. La descripción solo se sustituye si está vacía o es una de
// las plantillas sin tocar; si tiene texto de quien propone se queda, y la plantilla pedida se enseña aparte.
func (vm *PropFormVM) useTemplate(asked string) {
	vm.TemplateSlug = asked
	var t community.ProposalTemplate
	if asked != community.NoProposalTemplate {
		var ok bool
		if t, ok = vm.template(asked); !ok {
			vm.TemplateNotice = "Esa plantilla ya no está en el proyecto. Tu descripción sigue como estaba."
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
		vm.TemplateNotice = "Tu descripción se queda como está. Para dejarla vacía, bórrala."
		return
	}
	vm.TemplateNotice = "La descripción tiene texto tuyo y no se cambió."
	vm.TemplateOffered = t.Body
}
