package vbase

import (
	"jighub/internal/accounts"
	"jighub/internal/store"
	"strconv"
	"strings"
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

func (l *renameLines) Count(k int32, one, many string) {
	switch {
	case k == 1:
		*l = append(*l, one)
	case k > 1:
		*l = append(*l, strings.ReplaceAll(many, "N", strconv.Itoa(int(k))))
	}
}

func (l *renameLines) Org(e store.CountOrgRenameEffectsRow) {
	l.Count(e.Sites, "Un sitio web cambia de dirección. La de antes deja de funcionar: actualiza los enlaces que apunten a ella.",
		"N sitios web cambian de dirección. Las de antes dejan de funcionar: actualiza los enlaces que apunten a ellas.")
	l.Count(e.Webhooks, "Un webhook pasa a enviar el nombre nuevo: revisa lo que lo recibe si compara el nombre.",
		"N webhooks pasan a enviar el nombre nuevo: revisa lo que los recibe si compara el nombre.")
	l.Count(e.CiPolicies, "Los flujos de CI con el jighub_org de antes siguen funcionando. Actualízalos cuando puedas.",
		"Los flujos de CI con el jighub_org de antes siguen funcionando. Actualízalos cuando puedas.")
	l.Count(e.ScimTokens, "El proveedor de identidad sigue sincronizando con la dirección SCIM de antes.",
		"El proveedor de identidad sigue sincronizando con la dirección SCIM de antes.")
}

// Breaks son las cosas que quedan apuntando al nombre de antes.
func (vm OrgRenameVM) Breaks() []string {
	var l renameLines
	l.Org(vm.Preview.Effects)
	l = append(l, "Lo escrito con @"+vm.Org.Slug+"/equipo o "+vm.Org.Slug+"/proyecto#12 no se reescribe: sigue avisando y enlazando aquí.")
	return l
}

func (vm AccountRenameVM) Breaks() []string {
	var l renameLines
	if vm.Preview.Space != nil {
		l.Org(vm.Preview.Effects)
	}
	l = append(l, "Los @"+vm.Account.Handle+" ya escritos, también en CODEOWNERS, no se reescriben: siguen avisándote y sugiriéndote a ti.",
		"Los cambios nuevos que entren desde tus máquinas con jig llevan el nombre nuevo; los ya entrados conservan el de antes en jig.")
	return l
}

func (vm ProjectRenameVM) Breaks() []string {
	var l renameLines
	e := vm.Preview.Effects
	l.Count(e.Sites, "El sitio web cambia de dirección. La de antes deja de funcionar: actualiza los enlaces que apunten a ella.",
		"Los sitios web cambian de dirección.")
	l.Count(e.Webhooks, "Un webhook del proyecto pasa a enviar el nombre nuevo: revisa lo que lo recibe.",
		"N webhooks del proyecto pasan a enviar el nombre nuevo: revisa lo que los recibe.")
	l.Count(e.CiPolicies, "Los flujos de CI con el jighub_project de antes siguen funcionando. Actualízalos cuando puedas.",
		"Los flujos de CI con el jighub_project de antes siguen funcionando. Actualízalos cuando puedas.")
	l.Count(e.NpmPackages, "El package.json del paquete npm tiene que decir el nombre nuevo en jighub.project antes de publicar otra versión.",
		"Los package.json de sus N paquetes npm tienen que decir el nombre nuevo en jighub.project antes de publicar otra versión.")
	return l
}
