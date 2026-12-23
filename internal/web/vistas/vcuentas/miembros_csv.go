package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
	"net/url"
)

func membersCSVHref(vm vbase.OrgVM) string {
	return membersHref(vm, "/miembros.csv", url.Values{})
}

// membersMarkAllHref es la misma lista, con el mismo filtro y todos marcados.
func membersMarkAllHref(vm vbase.OrgVM) string {
	return membersHref(vm, "/miembros", url.Values{"marcar": {"todos"}})
}

// membersHref añade a la ruta el filtro puesto.
func membersHref(vm vbase.OrgVM, path string, q url.Values) string {
	href := "/orgs/" + vm.Org.Slug + path
	for k, v := range map[string]string{"q": vm.MemberFilter.Text, "rol": vm.MemberFilter.Role, "tipo": vm.MemberFilter.Kind} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if len(q) > 0 {
		href += "?" + q.Encode()
	}
	return href
}
