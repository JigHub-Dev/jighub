package authz_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Un cargo suma lo suyo y nada más, solo en su organización, y se va con la pertenencia.
func TestCargosDeOrganizacion(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	other, err := w.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "tercera", Name: "Tercera", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: w.reader.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.q.InsertOrgDuty(ctx, store.InsertOrgDutyParams{OrgID: w.org.ID, UserID: w.reader.ID, Duty: authz.DutySecurity}); err != nil {
		t.Fatal(err)
	}
	can := func(u store.User, act authz.Action, org store.Organization) bool {
		return w.az.Can(ctx, authz.ActorOf(u), act, authz.OrgRes(org.ID))
	}
	for _, act := range authz.DutyActions(authz.DutySecurity) {
		if !can(w.reader, act, w.org) {
			t.Errorf("con el cargo: %s", act)
		}
		if can(w.reader, act, other) {
			t.Errorf("en otra organización: %s", act)
		}
		if can(w.contrib, act, w.org) {
			t.Errorf("sin el cargo: %s", act)
		}
	}
	for _, act := range []authz.Action{authz.OrgSecurity, authz.OrgSettings, authz.OrgMembersManage, authz.OrgBilling} {
		if can(w.reader, act, w.org) {
			t.Errorf("el cargo de seguridad no da %s", act)
		}
	}
	if _, err := w.q.RemoveOrgMember(ctx, store.RemoveOrgMemberParams{OrgID: w.org.ID, UserID: w.reader.ID}); err != nil {
		t.Fatal(err)
	}
	if d, err := w.q.ListMemberDuties(ctx, store.ListMemberDutiesParams{OrgID: w.org.ID, UserID: w.reader.ID}); err != nil || len(d) != 0 {
		t.Errorf("el cargo sigue tras salir: %v %v", d, err)
	}
}
