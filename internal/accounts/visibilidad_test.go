package accounts_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// gateSink es un jig de pega: recuerda cómo quedó cada proyecto, puede pararse antes de aplicar una apertura y puede fallar
// después de aplicarla (la respuesta se pierde).
type gateSink struct {
	mu            sync.Mutex
	public        map[string]bool
	paused        chan struct{} // se cierra al llegar la primera apertura, que espera a `resume`
	resume        chan struct{}
	failAfterOpen error
}

func (g *gateSink) SetPublic(_ context.Context, _, project string, public bool) error {
	g.mu.Lock()
	paused, resume := g.paused, g.resume
	if public {
		g.paused = nil
	}
	g.mu.Unlock()
	if public && paused != nil {
		close(paused)
		<-resume
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.public[project] = public
	if public {
		return g.failAfterOpen
	}
	return nil
}

func (g *gateSink) isPublic(project string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.public[project]
}

// Mientras jig está abriendo un proyecto, el cambio que lo cierra se guarda ya en jighub y espera para escribir en jig: no se
// cruzan y gana el último.
func TestAbrirYCerrarNoSeCruzan(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	paused, resume := make(chan struct{}), make(chan struct{})
	sink := &gateSink{public: map[string]bool{}, paused: paused, resume: resume}
	e.svc.Sink = sink
	p := e.proj

	opened := make(chan error, 1)
	go func() {
		_, err := e.svc.SetVisibility(ctx, e.caller(e.maint), p, authz.VisPublic)
		opened <- err
	}()
	<-paused
	closed := make(chan error, 1)
	go func() {
		_, err := e.svc.SetVisibility(ctx, e.caller(e.maint), p, authz.VisPrivate) // `p` todavía dice privado
		closed <- err
	}()
	select {
	case err := <-closed:
		t.Fatalf("el cierre no esperó a la apertura en curso: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	// jig sigue sin contestar y jighub ya está cerrado, con el cierre apuntado.
	cur, err := e.q.GetProjectByID(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cur.Visibility != authz.VisPrivate || !e.svc.ClosePending(ctx, "web") {
		t.Fatalf("con jig lento el cierre no puede esperar en jighub: %s, pendiente %v", cur.Visibility, e.svc.ClosePending(ctx, "web"))
	}
	close(resume)
	if err := errors.Join(<-opened, <-closed); err != nil {
		t.Fatal(err)
	}
	if sink.isPublic("web") || e.svc.ClosePending(ctx, "web") {
		t.Fatal("jig quedó público, o el cierre sin confirmar, con el proyecto privado")
	}
}

// Si jig abre y la respuesta se pierde, se vuelve a cerrar y jighub se queda como estaba.
func TestAperturaSinRespuestaQuedaCerrada(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &gateSink{public: map[string]bool{}, failAfterOpen: errors.New("sin respuesta")}
	e.svc.Sink = sink
	_, err := e.svc.SetVisibility(ctx, e.caller(e.maint), e.proj, authz.VisPublic)
	wantKind(t, err, accounts.KindInvalid, "apertura sin respuesta")
	cur, err := e.q.GetProjectByID(ctx, e.proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cur.Visibility != authz.VisPrivate || sink.isPublic("web") {
		t.Fatalf("debe quedar cerrado en los dos: jighub %s, jig público %v", cur.Visibility, sink.isPublic("web"))
	}
	p, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "abierto", "Abierto", "", "abierto", authz.VisPublic)
	wantKind(t, err, accounts.KindInvalid, "alta pública sin respuesta")
	if sink.isPublic("abierto") {
		t.Fatalf("alta: jig quedó público (%v)", p.Slug)
	}
}

// jig tiene un solo interruptor: si otra organización lo registró como privado, no se abre.
func TestRegistroPrivadoEnOtraOrganizacionNoSeAbre(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &gateSink{public: map[string]bool{}}
	e.svc.Sink = sink
	other, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	// La segunda fila, de antes de que se rechazara registrar lo ajeno.
	if _, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: other.ID, Slug: "web", Name: "Web", JigdProject: "web", Visibility: authz.VisPrivate, CreatedBy: &e.admin.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetVisibility(ctx, e.caller(e.maint), e.proj, authz.VisPublic); err != nil {
		t.Fatal(err)
	}
	public, err := e.svc.ApplyVisibility(ctx, "", "web")
	if err != nil || public || sink.isPublic("web") {
		t.Fatalf("no debe abrirse: %s", fmt.Sprint(public, sink.isPublic("web"), err))
	}
}
