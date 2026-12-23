package sso

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestGruposDelProveedor(t *testing.T) {
	claims := map[string]json.RawMessage{"groups": json.RawMessage(`["dev"," dev ","ops",""]`), "roles": json.RawMessage(`"uno"`), "raro": json.RawMessage(`{"a":1}`)}
	if got := oidcGroups(claims, ""); !slices.Equal(got, []string{"dev", "ops"}) {
		t.Errorf("groups: %v", got)
	}
	if got := oidcGroups(claims, "roles"); !slices.Equal(got, []string{"uno"}) {
		t.Errorf("roles: %v", got)
	}
	if got := oidcGroups(claims, "raro"); got != nil {
		t.Errorf("raro: %v", got)
	}
	idx := map[string][]string{"memberof": {"cn=dev", "cn=dev"}, "otros": {"x"}}
	if got := samlGroups(idx, ""); !slices.Equal(got, []string{"cn=dev"}) {
		t.Errorf("memberOf: %v", got)
	}
	if got := samlGroups(idx, "Otros"); !slices.Equal(got, []string{"x"}) {
		t.Errorf("elegido: %v", got)
	}
}
