package onboarding_test

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/espacio"
	"jighub/internal/jigd"
	"jighub/internal/onboarding"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// jigBorra contesta a `project_delete` lo que toque y apunta con qué `id` se le pidió.
type jigBorra struct {
	onboarding.Jigd
	respuestas []error // nil: borrado, con copia
	ids        []string
}

func (j *jigBorra) ProjectDelete(ctx context.Context, _, _, _ string) (jigd.Deleted, error) {
	j.ids = append(j.ids, jigd.RequestID(ctx))
	err := j.respuestas[0]
	j.respuestas = j.respuestas[1:]
	if err != nil {
		return jigd.Deleted{}, err
	}
	size := int64(7)
	return jigd.Deleted{Backup: jigd.Backup{Bytes: &size, ExpiresMs: 1798891200000}}, nil
}

// anotador apunta lo que el borrado le pide al espacio.
type anotador struct {
	espacioFijo
	ids                 map[uuid.UUID]uuid.UUID // proyecto → anotación
	confirmadas         []uuid.UUID
	quitadas            []uuid.UUID
	noAnota, noConfirma error
}

func (a *anotador) ExpectCopy(_ context.Context, p store.Project) (store.DeletedBackup, bool, error) {
	if a.noAnota != nil {
		return store.DeletedBackup{}, false, a.noAnota
	}
	if id, ok := a.ids[p.ID]; ok {
		return store.DeletedBackup{ID: id}, false, nil
	}
	a.ids[p.ID] = uuid.New()
	return store.DeletedBackup{ID: a.ids[p.ID]}, true, nil
}

func (a *anotador) ConfirmCopy(_ context.Context, note store.DeletedBackup, _, _ int64) error {
	if a.noConfirma != nil {
		return a.noConfirma
	}
	a.confirmadas = append(a.confirmadas, note.ID)
	return nil
}

func (a *anotador) DropCopy(_ context.Context, id uuid.UUID) error {
	a.quitadas = append(a.quitadas, id)
	for p, x := range a.ids {
		if x == id {
			delete(a.ids, p)
		}
	}
	return nil
}

// cortado es el error de un borrado que salió hacia jig y se quedó sin respuesta: el de verdad, con un jigd que cuelga.
func cortado(t *testing.T) error {
	t.Helper()
	dir, err := os.MkdirTemp("", "j")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = bufio.NewReader(c).ReadString('\n')
			_ = c.Close()
		}
	}()
	_, err = jigd.New(filepath.Join(dir, "s")).ProjectDelete(context.Background(), "x", "x", "a")
	if !jigd.MaybeDone(err) {
		t.Fatalf("se esperaba un error que no dice si se hizo: %v", err)
	}
	return err
}

// Quién paga la copia se anota antes de borrar; se quita si jig se niega o la petición no llega a salir; y si no se puede anotar lo que jig guardó, el proyecto
// sigue en jighub y repetir lo pide con el mismo `id`, así que jig contesta lo mismo.
func TestElBorradoAnotaAntesQuienPagaLaCopia(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	p, err := e.svc.Create(ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "viejo", Visibility: authz.VisPrivate, Initial: onboarding.Initial{Readme: true}})
	if err != nil {
		t.Fatal(err)
	}
	jig := &jigBorra{Jigd: e.svc.JD}
	space := &anotador{ids: map[uuid.UUID]uuid.UUID{}}
	e.svc.JD, e.svc.Space = jig, space
	del := func() error {
		_, err := e.svc.Delete(ctx, e.caller(e.owner), p, "viejo")
		return err
	}
	sigue := func() {
		t.Helper()
		if _, err := e.q.GetProjectByID(ctx, p.ID); err != nil {
			t.Fatalf("no debía borrarse: %v", err)
		}
	}

	space.noAnota = errors.New("sin base")
	if err := del(); err == nil || len(jig.ids) != 0 {
		t.Fatalf("sin anotar no se pide el borrado: %v, %d peticiones", err, len(jig.ids))
	}
	sigue()
	space.noAnota = nil

	jig.respuestas = []error{&jigd.Error{Op: "project_delete", Code: "Busy", Message: "ocupado"}}
	if err := del(); err == nil || len(space.quitadas) != 1 {
		t.Fatalf("jig se negó: %v, quitadas %d", err, len(space.quitadas))
	}
	sigue()

	// No hubo conexión: la petición no salió y no queda anotada.
	jig.respuestas = []error{jigd.ErrUnavailable}
	if err := del(); err == nil || len(space.quitadas) != 2 || len(space.ids) != 0 {
		t.Fatalf("sin conexión: %v, quitadas %d", err, len(space.quitadas))
	}
	sigue()

	// Se cortó la conexión: no se sabe si llegó, así que la anotación se queda.
	jig.respuestas = []error{cortado(t)}
	if err := del(); err == nil || len(space.quitadas) != 2 || len(space.ids) != 1 {
		t.Fatalf("sin respuesta: %v, quitadas %d", err, len(space.quitadas))
	}
	sigue()

	space.noConfirma = errors.New("sin base")
	jig.respuestas = []error{nil, nil}
	if err := del(); err == nil {
		t.Fatal("sin anotar la copia, el borrado no puede darse por hecho")
	}
	sigue()
	space.noConfirma = nil
	if err := del(); err != nil {
		t.Fatal(err)
	}
	// Los dos primeros no dejaron anotación; los tres siguientes son el mismo borrado.
	if last := slices.Compact(slices.Clone(jig.ids[2:])); len(jig.ids) != 5 || len(last) != 1 || last[0] == "" || last[0] == jig.ids[1] {
		t.Fatalf("los reintentos deben llevar el mismo id: %q", jig.ids)
	}
	if len(space.confirmadas) != 1 || space.confirmadas[0] != space.ids[p.ID] {
		t.Fatalf("confirmadas %v", space.confirmadas)
	}
}

// jigDoble recibe el mismo borrado dos veces a la vez: al primero contesta «ocupado» cuando ya llegó el segundo, y al segundo
// le contesta que borró cuando el primero ya terminó.
type jigDoble struct {
	onboarding.Jigd
	n                                atomic.Int32
	first, second, firstAnsweredDone chan struct{}
}

func (j *jigDoble) ProjectDelete(context.Context, string, string, string) (jigd.Deleted, error) {
	if j.n.Add(1) == 1 {
		close(j.first)
		<-j.second
		return jigd.Deleted{}, &jigd.Error{Op: "project_delete", Code: "Busy", Message: "ocupado"}
	}
	close(j.second)
	<-j.firstAnsweredDone
	size := int64(7)
	return jigd.Deleted{Backup: jigd.Backup{Bytes: &size, ExpiresMs: 1798891200000}}, nil
}

// Doble envío: la petición que falla no deja sin pagar la copia de la que borró.
func TestDosBorradosALaVezLaCopiaLaPagaSuDueno(t *testing.T) {
	e := newEnv(t)
	p, err := e.svc.Create(e.ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "doble", Visibility: authz.VisPrivate, Initial: onboarding.Initial{Readme: true}})
	if err != nil {
		t.Fatal(err)
	}
	jig := &jigDoble{Jigd: e.svc.JD, first: make(chan struct{}), second: make(chan struct{}), firstAnsweredDone: make(chan struct{})}
	e.svc.JD, e.svc.Space = jig, espacio.New(e.svc.Pool, e.jd.client, quota.New(e.svc.Pool, true))
	del := func() chan error {
		out := make(chan error, 1)
		go func() {
			_, err := e.svc.Delete(e.ctx, e.caller(e.owner), p, "doble")
			out <- err
		}()
		return out
	}
	a := del()
	<-jig.first
	b := del()
	if err := <-a; err == nil {
		t.Fatal("la primera debía fallar")
	}
	close(jig.firstAnsweredDone)
	if err := <-b; err != nil {
		t.Fatal(err)
	}
	rows, err := e.q.ListDeletedBackups(e.ctx)
	if err != nil || len(rows) != 1 || rows[0].Bytes == nil || *rows[0].Bytes != 7 || rows[0].OwnerID == uuid.Nil {
		t.Fatalf("la copia quedó sin pagar: %v %+v", err, rows)
	}
}
