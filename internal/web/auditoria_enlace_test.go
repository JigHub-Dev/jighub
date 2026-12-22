package web

import "testing"

func TestEnlaceDeUnHechoAuditado(t *testing.T) {
	for _, c := range []struct{ action, kind, id, detail, want string }{
		{"proposal.merged", "project", "app", `{"proyecto":"app","propuesta":3,"tx":9}`, "/equipo/app/propuestas/3"},
		{"proposal.landed_unmarked", "project", "app", `{"proyecto":"app","propuesta":3,"tx":9}`, "/equipo/app/propuestas/3"},
		{"code.revert", "project", "x", `{"proyecto":"app","reverts":4,"tx":10}`, "/equipo/app/cambio/10"},
		{"code.revert", "project", "x", `{"proyecto":"app","reverts":4,"pending":true}`, "/equipo/app/aprobaciones"},
		{"code.graft", "project", "x", `{"proyecto":"app","source":4,"trunk":"v1","as":2}`, "/equipo/app/cambio/4"},
		{"approval.approve", "approval", "app/A1", `{"proyecto":"app"}`, "/equipo/app/aprobaciones/historial"},
		{"approval.approve", "approval", "app/v1:A1", `{"proyecto":"app","tronco":"v1"}`, "/equipo/app/aprobaciones/historial?destino=v1"},
		{"project.visibility", "project", "app", `{"antes":"private","después":"public"}`, "/equipo/app"},
		{"project.deleted", "project", "app", `{"jigd":"app"}`, ""},
		{"code.revert", "project", "x", `{"reverts":4,"tx":10}`, ""},
	} {
		if got := auditHref("equipo", c.action, c.kind, c.id, []byte(c.detail)); got != c.want {
			t.Errorf("%s %s: %q, se esperaba %q", c.action, c.detail, got, c.want)
		}
	}
}
