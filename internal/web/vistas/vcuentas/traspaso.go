package vcuentas

import (
	"context"

	"jighub/internal/accounts"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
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
func (vm TransferVM) Losses(ctx context.Context) []string {
	var out []string
	if len(vm.Preview.Teams) > 0 {
		var names []string
		for _, t := range vm.Preview.Teams {
			names = append(names, t.Slug)
		}
		out = append(out, textos.CuentasEmpresaTraspasoAccesoEquipos.T(ctx, strings.Join(names, ", ")))
	}
	if len(vm.Preview.Secrets) > 0 {
		out = append(out, textos.CuentasEmpresaTraspasoSecretos.T(ctx, strings.Join(vm.Preview.Secrets, ", ")))
	}
	n := vm.Preview.Losses
	count := func(k int32, many idioma.Plural) {
		if k > 0 {
			out = append(out, many.T(ctx, int(k)))
		}
	}
	org := vm.Ref.Org.Slug
	switch {
	case n.Agents == 1:
		out = append(out, textos.CuentasEmpresaTraspasoUnAgente.T(ctx, org))
	case n.Agents > 1:
		out = append(out, textos.CuentasEmpresaTraspasoVariosAgentes.T(ctx, int(n.Agents), org))
	}
	count(n.Runners, textos.CuentasEmpresaTraspasoRunners)
	count(n.CiPolicies, textos.CuentasEmpresaTraspasoPoliticasCI)
	count(n.Webhooks, textos.CuentasEmpresaTraspasoWebhooks)
	count(n.Mirrors, textos.CuentasEmpresaTraspasoEnvios)
	count(n.DeployKeys, textos.CuentasEmpresaTraspasoLlaves)
	count(n.Automations, textos.CuentasEmpresaTraspasoAutomatas)
	count(n.Sites, textos.CuentasEmpresaTraspasoSitios)
	return out
}
