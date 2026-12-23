package vcuentas

import (
	"jighub/internal/accounts"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"strings"
)

// TransferVM es la pantalla de traspaso.
type TransferVM struct {
	vbase.ProjectSettingsVM
	Preview  accounts.TransferPreview
	Targets  []store.Organization // a las que puede llevarlo quien mira
	Archived bool
}

// Losses son las líneas de lo que se borra o deja de tener acceso, solo las que aplican a este proyecto.
func (vm TransferVM) Losses() []string {
	var out []string
	if len(vm.Preview.Teams) > 0 {
		var names []string
		for _, t := range vm.Preview.Teams {
			names = append(names, t.Slug)
		}
		out = append(out, "El acceso de estos equipos: "+strings.Join(names, ", ")+".")
	}
	if len(vm.Preview.Secrets) > 0 {
		out = append(out, "Los secretos de tareas del proyecto, que hay que volver a escribir en el destino: "+strings.Join(vm.Preview.Secrets, ", ")+".")
	}
	n := vm.Preview.Losses
	count := func(k int32, one, many string) {
		switch {
		case k == 1:
			out = append(out, one)
		case k > 1:
			out = append(out, strings.ReplaceAll(many, "N", strconv.Itoa(int(k))))
		}
	}
	count(n.Agents, "El acceso de un agente de "+vm.Ref.Org.Slug+".", "El acceso de N agentes de "+vm.Ref.Org.Slug+".")
	count(n.Runners, "La asignación de un runner.", "La asignación de N runners.")
	count(n.CiPolicies, "Una política de identidad de CI.", "N políticas de identidad de CI.")
	count(n.Webhooks, "Un webhook del proyecto.", "N webhooks del proyecto.")
	count(n.Mirrors, "El envío a git y su credencial.", "N envíos a git y sus credenciales.")
	count(n.DeployKeys, "La llave SSH del proyecto.", "N llaves SSH del proyecto.")
	count(n.Automations, "Una automatización.", "N automatizaciones.")
	count(n.Sites, "El sitio web publicado: se apaga y se vuelve a encender desde Ajustes, con la dirección nueva.", "N sitios web publicados.")
	count(n.BoardCards, "La tarjeta de un issue en un tablero de "+vm.Ref.Org.Slug+".", "N tarjetas de sus issues en tableros de "+vm.Ref.Org.Slug+".")
	return out
}
