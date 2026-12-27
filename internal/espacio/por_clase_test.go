package espacio_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/espacio"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// fullOf es el rechazo por falta de espacio.
func fullOf(t *testing.T, err error) *quota.Exceeded {
	t.Helper()
	var full *quota.Exceeded
	if !errors.As(err, &full) {
		t.Fatalf("quería «no queda espacio», dio %v", err)
	}
	return full
}

// Con el dueño pasado porque ahora cuenta la copia para `git clone`, el rechazo y el aviso dicen cuánto es de cada cosa; a quien no
// puede leer el proyecto no se le dan sus cifras por clase.
func TestPasadoDelTopeDiceQueOcupaPorClase(t *testing.T) {
	e := newEnv(t, 600)
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	p := e.project(org, "app")
	e.jig.bytes[p.JigdProject] = 166 * mb
	e.jig.mirrors = map[string]int64{p.JigdProject: 479 * mb}
	e.svc.CanRead = func(context.Context, uuid.UUID, store.Project) bool { return true }
	asked := authz.WithActor(context.Background(), func() authz.Actor { return authz.ActorOf(ana) })

	const git = "copia para git clone 479 MB (solo se va al borrar el proyecto)"
	for name, said := range map[string]string{
		"rechazo":     fullOf(t, e.svc.CheckRoom(asked, org.ID, 1)).Error(),
		"explicación": e.svc.Explain(asked, org.ID, ana.ID, 0),
	} {
		if !strings.Contains(said, git) || !strings.Contains(said, "código e historial 166 MB") {
			t.Errorf("%s: %s", name, said)
		}
	}
	if err := e.svc.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	var body string
	if err := e.pool.QueryRow(context.Background(), "SELECT body FROM notifications WHERE kind = 'espacio'").Scan(&body); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, git) {
		t.Errorf("aviso: %s", body)
	}

	e.svc.CanRead = func(context.Context, uuid.UUID, store.Project) bool { return false }
	for name, said := range map[string]string{
		"rechazo":     fullOf(t, e.svc.CheckRoom(asked, org.ID, 1)).Error(),
		"explicación": e.svc.Explain(asked, org.ID, ana.ID, 0),
	} {
		if strings.Contains(said, "479 MB") || strings.Contains(said, "166 MB") {
			t.Errorf("%s: da cifras por clase de lo que no se puede leer: %s", name, said)
		}
	}
}

// Estar pasado del tope no impide preparar ni guardar una descarga; la instalación llena sí.
func TestPasadoDelTopeSePuedeDescargar(t *testing.T) {
	e := newEnv(t, 5)
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	p := e.project(org, "app")
	e.jig.bytes[p.JigdProject] = 9 * mb
	ctx := context.Background()
	wantFull(t, e.svc.CheckRoom(ctx, org.ID, 1))
	if err := e.svc.CheckDownload(ctx, org.ID, mb); err != nil {
		t.Fatalf("pedir la descarga: %v", err)
	}
	id := uuid.New()
	if err := e.svc.HoldDownload(ctx, org.ID, id, mb, time.Hour); err != nil {
		t.Fatalf("guardarla: %v", err)
	}
	st, err := e.svc.Balance(ctx, espacio.Person(ana.ID), 0, nil)
	if err != nil || st.Held != mb {
		t.Fatalf("el archivo cuenta mientras exista: %d %v", st.Held, err)
	}
	e.svc.Total = 1 * mb
	if full := fullOf(t, e.svc.HoldDownload(ctx, org.ID, uuid.New(), mb, time.Hour)); !full.Installation {
		t.Errorf("con la instalación llena: %+v", full)
	}
}
