package oauthsrv_test

import (
	"testing"

	"jighub/internal/store"
)

func TestApprovalRequestsReachTheOwnersAndCloseWhenApproved(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.cora, false, "project.read")
	mallory, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "mallory", DisplayName: "Mallory"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RequestApproval(e.ctx, e.caller(e.beto), e.org.ID, app); err == nil {
		t.Fatal("sin la política activa no hay nada que pedir")
	}
	if err := e.svc.SetRequireApproval(e.ctx, e.caller(e.ana), e.org.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RequestApproval(e.ctx, e.caller(mallory), e.org.ID, app); err == nil {
		t.Fatal("quien no es de la organización no puede pedirlo")
	}
	for range 2 { // pedirlo dos veces no duplica
		if err := e.svc.RequestApproval(e.ctx, e.caller(e.beto), e.org.ID, app); err != nil {
			t.Fatal(err)
		}
	}
	p, err := e.svc.OrgPolicyOf(e.ctx, e.caller(e.ana), e.org.ID)
	if err != nil || len(p.Requests) != 1 || p.Requests[0].Askers != "@beto" || p.Requests[0].ClientID != app.ClientID {
		t.Fatalf("solicitudes: %+v %v", p.Requests, err)
	}
	if asked, err := e.svc.RequestedOrgs(e.ctx, e.beto.ID, app.ID); err != nil || !asked[e.org.ID] {
		t.Fatalf("beto ya la pidió: %v %v", asked, err)
	}
	if err := e.svc.DismissRequest(e.ctx, e.caller(e.beto), e.org.ID, app.ID); err == nil {
		t.Fatal("descartar es solo de dueños")
	}
	if err := e.svc.ApproveForOrg(e.ctx, e.caller(e.ana), e.org.ID, app.ClientID); err != nil {
		t.Fatal(err)
	}
	if p, err = e.svc.OrgPolicyOf(e.ctx, e.caller(e.ana), e.org.ID); err != nil || len(p.Requests) != 0 {
		t.Fatalf("aprobar cierra las solicitudes: %+v %v", p.Requests, err)
	}
}
