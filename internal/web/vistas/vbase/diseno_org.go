package vbase

import (
	"context"

	"jighub/internal/community"
	"jighub/internal/diseno"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// OrgDesignDocVM es lo que los bloques enseñan de una organización: lo que ve alguien sin cuenta.
type OrgDesignDocVM struct {
	Org       store.Organization
	Intro     ProfileIntroVM
	Projects  []CardVM
	Members   []PersonRef
	Links     []community.Link
	Followers int
}

func (vm DesignVM) Action() string {
	if vm.Org == "" {
		return "/ajustes/perfil/diseno"
	}
	return "/orgs/" + vm.Org + "/diseno"
}

func (vm DesignVM) Preview() string {
	if vm.Org == "" {
		return "/u/" + vm.Handle + "/diseno-doc?borrador=1"
	}
	return "/orgs/" + vm.Org + "/diseno-doc?borrador=1"
}

func (vm DesignVM) Allowed() []string {
	if vm.Org == "" {
		return diseno.Blocks
	}
	return diseno.OrgBlocks
}

func (vm DesignVM) Presets() []diseno.Preset {
	if vm.Org == "" {
		return diseno.Presets
	}
	return diseno.OrgPresets
}

// examples: los ejemplos de HTML usan bloques de un perfil; una organización no tiene.
func (vm DesignVM) Examples() []diseno.Example {
	if vm.Org == "" {
		return diseno.Examples()
	}
	return nil
}

func (vm DesignVM) prompt(ctx context.Context) string {
	if vm.Org == "" {
		return designPrompt(ctx, vm.Handle)
	}
	s := textos.ComunidadPortalDisenoPedirOrg.T(ctx, vm.Org)
	for _, b := range diseno.OrgBlocks {
		s += " <jh-" + b + "></jh-" + b + ">"
	}
	return s + textos.ComunidadPortalDisenoPedirOrgClases.T(ctx)
}
