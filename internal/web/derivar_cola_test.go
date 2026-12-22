package web_test

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/jobs"
)

// Con una copia en marcha, la siguiente va a la cola sin esperar en la petición, se cuenta como «en cola» y sale cuando le toca.
func TestDerivarConTurno(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	rc, err := jobs.New(e.pl, e.q, nil, jobs.WithCopies(e.srv))
	if err != nil {
		t.Fatal(err)
	}
	e.srv.SetJobs(rc)
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	release := e.srv.TakeCopySlot(ana.ID)

	w := e.cpost(t, "/equipo/jig/derivar", url.Values{"org": {"equipo"}, "nombre": {"jig-ana"}})
	at := w.Header().Get("Location")
	id, err := strconv.ParseInt(strings.TrimPrefix(at, "/equipo/jig/derivar/"), 10, 64)
	if w.Code != 303 || err != nil || len(lastJigd.copies) != 0 {
		t.Fatalf("con una en marcha va a la cola: %d %q %v", w.Code, at, lastJigd.copies)
	}
	expect(t, e.get(t, at), 200, "En cola")
	if w := (&env{h: e.h, q: e.q}).get(t, at); w.Code != 404 {
		t.Errorf("la copia en cola solo la ve quien la pidió: %d", w.Code)
	}
	if w := e.cpost(t, "/equipo/jig/derivar", url.Values{"org": {"equipo"}, "nombre": {"jig-otra"}}); w.Header().Get("Location") != "/equipo/jig/derivar" {
		t.Errorf("una sola en cola por persona: %s", w.Header().Get("Location"))
	}

	job, err := rc.JobGet(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var args jobs.CopyArgs
	if err := json.Unmarshal(job.EncodedArgs, &args); err != nil {
		t.Fatal(err)
	}
	if res, wait, err := e.srv.RunCopy(ctx, args); err != nil || wait == nil {
		t.Fatalf("sin turno se repite: %+v %v %v", res, wait, err)
	}
	release()
	res, wait, err := e.srv.RunCopy(ctx, args)
	if err != nil || wait != nil || res.URL != "/equipo/jig-ana" || len(lastJigd.copies) != 1 {
		t.Fatalf("con turno se copia: %+v %v %v %v", res, wait, err, lastJigd.copies)
	}
}

// Lo que cambió mientras esperaba se vuelve a mirar, y sin llamar a jig: cuenta desactivada, sesión cerrada o sin el SSO que ahora
// se exige, u origen archivado.
func TestCopiaEnColaSeNiega(t *testing.T) {
	for name, change := range map[string]string{
		"desactivada":    "UPDATE users SET disabled_at = now() WHERE id = $1",
		"sesion cerrada": "DELETE FROM sessions WHERE user_id = $1",
		"exige sso":      "UPDATE organizations SET require_sso = true WHERE $1::uuid IS NOT NULL",
		"archivado":      "UPDATE projects SET archived_at = now() WHERE slug = 'jig' AND $1::uuid IS NOT NULL",
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.login(t)
			ctx := context.Background()
			rc, err := jobs.New(e.pl, e.q, nil, jobs.WithCopies(e.srv))
			if err != nil {
				t.Fatal(err)
			}
			e.srv.SetJobs(rc)
			ana, err := e.q.GetUserByHandle(ctx, "ana")
			if err != nil {
				t.Fatal(err)
			}
			release := e.srv.TakeCopySlot(ana.ID)
			w := e.cpost(t, "/equipo/jig/derivar", url.Values{"org": {"equipo"}, "nombre": {"jig-ana"}})
			id, err := strconv.ParseInt(strings.TrimPrefix(w.Header().Get("Location"), "/equipo/jig/derivar/"), 10, 64)
			if err != nil {
				t.Fatal(w.Header().Get("Location"))
			}
			release()
			job, err := rc.JobGet(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			var args jobs.CopyArgs
			if err := json.Unmarshal(job.EncodedArgs, &args); err != nil {
				t.Fatal(err)
			}
			if _, err := e.pl.Exec(ctx, change, ana.ID); err != nil {
				t.Fatal(err)
			}
			res, wait, err := e.srv.RunCopy(ctx, args)
			if err != nil || wait != nil || res.Error == "" || len(lastJigd.copies) != 0 {
				t.Fatalf("debía negarse: %+v %v %v %v", res, wait, err, lastJigd.copies)
			}
		})
	}
}

// Una copia cortada a medias por un reinicio deja su reserva viva: la cola espera a que venza en vez de dar el nombre por ocupado.
func TestCopiaEnColaEsperaSuReserva(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	rc, err := jobs.New(e.pl, e.q, nil, jobs.WithCopies(e.srv))
	if err != nil {
		t.Fatal(err)
	}
	e.srv.SetJobs(rc)
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	release := e.srv.TakeCopySlot(ana.ID)
	w := e.cpost(t, "/equipo/jig/derivar", url.Values{"org": {"equipo"}, "nombre": {"jig-ana"}})
	id, err := strconv.ParseInt(strings.TrimPrefix(w.Header().Get("Location"), "/equipo/jig/derivar/"), 10, 64)
	if err != nil {
		t.Fatal(w.Header().Get("Location"))
	}
	release()
	job, err := rc.JobGet(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var args jobs.CopyArgs
	if err := json.Unmarshal(job.EncodedArgs, &args); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `INSERT INTO project_reservations (org_id, slug, jigd_project, requested_by, origin_project_id, expires_at)
VALUES ($1, 'jig-ana', 'jig-ana', $2, $3, now() + interval '10 minutes')`, args.TargetOrg, ana.ID, args.Origin); err != nil {
		t.Fatal(err)
	}
	res, wait, err := e.srv.RunCopy(ctx, args)
	if err != nil || wait == nil || res.Error != "" || len(lastJigd.copies) != 0 {
		t.Fatalf("con su reserva viva espera: %+v %v %v %v", res, wait, err, lastJigd.copies)
	}
	if _, err := e.pl.Exec(ctx, "UPDATE project_reservations SET expires_at = now()"); err != nil {
		t.Fatal(err)
	}
	res, wait, err = e.srv.RunCopy(ctx, args)
	if err != nil || wait != nil || res.URL != "/equipo/jig-ana" || len(lastJigd.copies) != 1 {
		t.Fatalf("vencida, se copia: %+v %v %v %v", res, wait, err, lastJigd.copies)
	}
}

// «Confirma que eres tú» cambia el token de la sesión sin cerrarla: la copia en cola sale igual.
func TestCopiaEnColaTrasConfirmar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	rc, err := jobs.New(e.pl, e.q, nil, jobs.WithCopies(e.srv))
	if err != nil {
		t.Fatal(err)
	}
	e.srv.SetJobs(rc)
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	release := e.srv.TakeCopySlot(ana.ID)
	w := e.cpost(t, "/equipo/jig/derivar", url.Values{"org": {"equipo"}, "nombre": {"jig-ana"}})
	id, err := strconv.ParseInt(strings.TrimPrefix(w.Header().Get("Location"), "/equipo/jig/derivar/"), 10, 64)
	if err != nil {
		t.Fatal(w.Header().Get("Location"))
	}
	release()
	job, err := rc.JobGet(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var args jobs.CopyArgs
	if err := json.Unmarshal(job.EncodedArgs, &args); err != nil {
		t.Fatal(err)
	}
	if next, err := e.service.Confirm(ctx, ana, e.cookie.Value, auth.ProofRecovery, ""); err != nil || next == e.cookie.Value {
		t.Fatalf("confirmar rota el token: %v", err)
	}
	res, wait, err := e.srv.RunCopy(ctx, args)
	if err != nil || wait != nil || res.URL != "/equipo/jig-ana" || len(lastJigd.copies) != 1 {
		t.Fatalf("la sesión sigue abierta: %+v %v %v %v", res, wait, err, lastJigd.copies)
	}
}
