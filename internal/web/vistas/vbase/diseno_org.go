package vbase

import (
	"jighub/internal/community"
	"jighub/internal/diseno"
	"jighub/internal/store"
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

func (vm DesignVM) prompt() string {
	if vm.Org == "" {
		return designPrompt(vm.Handle)
	}
	s := "Diseña la página de mi organización en jighub (" + vm.Org + "). Devuélveme dos archivos: perfil.html (solo el contenido del body) y perfil.css.\n" +
		"Reglas: sin JavaScript, sin formularios, sin @import ni @font-face. Las tipografías disponibles son Geist, Geist Mono y Bricolage Grotesque.\n" +
		"Coloca los bloques de jighub con estas etiquetas, cada una una sola vez y con su cierre:"
	for _, b := range diseno.OrgBlocks {
		s += " <jh-" + b + "></jh-" + b + ">"
	}
	return s + ".\nLos bloques usan las clases jh-readme, jh-fijados, jh-proyectos-todos, jh-proyectos, jh-proyecto, jh-miembros, jh-datos, jh-seguidores, jh-lista-limpia y jh-tenue, " +
		"y las variables --jh-fondo, --jh-texto, --jh-texto-2, --jh-linea, --jh-panel, --jh-acento, --jh-fuente, --jh-radio, --jh-borde y --jh-hueco. " +
		"Tiene que verse bien en un móvil y leerse bien (contraste 4,5:1).\nAntes de escribir, pregúntame qué queremos transmitir."
}
