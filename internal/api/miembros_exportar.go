package api

// La lista de miembros en CSV (internal/accounts/miembros_exportar.go). Mismos filtros y mismo permiso que GET /members.

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

const membersExportRoute = "GET /api/v1/orgs/{org}/members-export"

func init() {
	docs[membersExportRoute] = opDoc{Tag: tOrgs, Summary: "Descargar la lista de miembros en CSV", Perm: authz.OrgRead, Download: "text/csv",
		Query: []Param{{Name: "q", In: "query", Type: "string", Desc: "Texto en el usuario o en el nombre."},
			{Name: "role", In: "query", Type: "string", Desc: "reader, contributor, maintainer u owner."},
			{Name: "kind", In: "query", Type: "string", Desc: "person o agent."}},
		Desc: "Una línea por cuenta: usuario, nombre, tipo, rol, desde cuándo y sus equipos. Bajarla queda en la auditoría."}
}

func (a *API) registerMembersExport() {
	a.handle(membersExportRoute, a.need(a.membersExport))
}

func (a *API) membersExport(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	q := r.URL.Query()
	rows, err := a.d.Accounts.ExportMembers(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org,
		accounts.MemberFilter{Text: q.Get("q"), Role: q.Get("role"), Kind: q.Get("kind")})
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="miembros-`+org.Slug+`.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	_ = accounts.WriteMembersCSV(w, rows)
}
