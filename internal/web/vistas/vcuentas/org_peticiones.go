package vcuentas

import (
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// OrgJoinVM es la página de pedir entrar: a quien decide, la lista; a los demás, el formulario o lo que ya pidió.
type OrgJoinVM struct {
	Page      vbase.Page
	Org       store.Organization
	CanDecide bool
	Member    bool
	Requests  []store.ListOrgAccessRequestsRow
	Mine      *store.GetPendingOrgAccessRequestRow
}

func OrgJoinPath(org store.Organization) string { return "/orgs/" + org.Slug + "/pedir-entrar" }
