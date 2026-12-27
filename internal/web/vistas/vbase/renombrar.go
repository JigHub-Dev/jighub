package vbase

import (
	"context"

	"jighub/internal/accounts"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// OrgRenameVM, AccountRenameVM y ProjectRenameVM son las tres pantallas.
type OrgRenameVM struct {
	OrgVM
	Preview accounts.OrgRenamePreview
}

type AccountRenameVM struct {
	Page
	Account store.User
	Preview accounts.AccountRenamePreview
}

type ProjectRenameVM struct {
	ProjectSettingsVM
	Preview accounts.ProjectRenamePreview
}

// renameLines junta las líneas que aplican, con su número.
type renameLines []string

func (l *renameLines) Count(ctx context.Context, k int32, line idioma.Plural) {
	if k > 0 {
		*l = append(*l, line.T(ctx, int(k)))
	}
}

func (l *renameLines) Org(ctx context.Context, e store.CountOrgRenameEffectsRow) {
	l.Count(ctx, e.Sites, textos.ProyectoAjustesRenOrgSitios)
	l.Count(ctx, e.Webhooks, textos.ProyectoAjustesRenOrgWebhooks)
	l.Count(ctx, e.CiPolicies, textos.ProyectoAjustesRenOrgCi)
	l.Count(ctx, e.ScimTokens, textos.ProyectoAjustesRenScim)
}

// Breaks son las cosas que quedan apuntando al nombre de antes.
func (vm OrgRenameVM) Breaks(ctx context.Context) []string {
	var l renameLines
	l.Org(ctx, vm.Preview.Effects)
	l = append(l, textos.ProyectoAjustesRenOrgEscrito.T(ctx, vm.Org.Slug, vm.Org.Slug))
	return l
}

func (vm AccountRenameVM) Breaks(ctx context.Context) []string {
	var l renameLines
	if vm.Preview.Space != nil {
		l.Org(ctx, vm.Preview.Effects)
	}
	l = append(l, textos.ProyectoAjustesRenCuentaEscritos.T(ctx, vm.Account.Handle), textos.ProyectoAjustesRenCuentaJig.T(ctx))
	return l
}

func (vm ProjectRenameVM) Breaks(ctx context.Context) []string {
	var l renameLines
	e := vm.Preview.Effects
	l.Count(ctx, e.Sites, textos.ProyectoAjustesRenProySitios)
	l.Count(ctx, e.Webhooks, textos.ProyectoAjustesRenProyWebhooks)
	l.Count(ctx, e.CiPolicies, textos.ProyectoAjustesRenProyCi)
	l.Count(ctx, e.NpmPackages, textos.ProyectoAjustesRenNpm)
	return l
}
