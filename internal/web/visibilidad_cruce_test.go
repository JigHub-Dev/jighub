package web_test

import (
	"context"
	"sync/atomic"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// La sincronización recorre una lista leída al empezar. Un proyecto que pasa a privado durante el recorrido no puede volver a
// quedar público en jig por lo que decía esa lista.
func TestSincronizacionNoReabreLoQueSeCerro(t *testing.T) {
	accessMu.Lock()
	publicIn = map[string]bool{"acuario": true}
	accessMu.Unlock()
	t.Cleanup(func() { accessMu.Lock(); onAccessRead = nil; accessMu.Unlock() })
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	// Se registra después de `jig`: la pasada lo mira el último.
	acuario, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "acuario", Name: "acuario", JigdProject: "acuario", Visibility: authz.VisPublic})
	if err != nil {
		t.Fatal(err)
	}
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}

	paused, resume := make(chan struct{}), make(chan struct{})
	var stopped atomic.Bool
	accessMu.Lock()
	onAccessRead = func(string) {
		// Solo la primera lectura se queda parada: con sync.Once las de SetVisibility esperaban detrás hasta agotar su plazo.
		if stopped.CompareAndSwap(false, true) {
			close(paused)
			<-resume
		}
	}
	accessMu.Unlock()
	done := make(chan struct{})
	go func() { e.srv.SyncVisibility(ctx); close(done) }()
	<-paused // la pasada ya leyó la lista, con `acuario` público
	_, err = e.srv.Accounts().SetVisibility(ctx, accounts.Caller{Actor: authz.ActorOf(ana)}, acuario, authz.VisPrivate)
	close(resume)
	<-done
	if err != nil {
		t.Fatal(err)
	}
	accessMu.Lock()
	defer accessMu.Unlock()
	if publicIn["acuario"] {
		t.Fatal("la sincronización volvió a publicar en jig un proyecto que se acababa de hacer privado")
	}
}
