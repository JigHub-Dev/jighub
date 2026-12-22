package web_test

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Más altas que el tope diario por quien añade: ninguna repetida debe gastarlo.
const accessPerDayTest = 25

// El aviso de acceso lo provoca quien quiera: no puede llevar texto libre, repetirse ni salir por el proyecto.
func TestAvisoDeAccesoConFreno(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	bus := live.NewBus()
	e.srv.SetVivo(notify.New(e.q, nil, bus), bus, nil)
	ctx := context.Background()
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	for range accessPerDayTest {
		e.cpost(t, "/orgs/equipo/miembros", url.Values{"usuario": {"beto"}, "rol": {"contributor"}})
		e.cpost(t, "/orgs/equipo/miembros/"+beto.ID.String()+"/quitar", url.Values{})
	}
	rows, err := e.q.ListInbox(ctx, store.ListInboxParams{UserID: beto.ID, MaxFilas: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("repetir el alta deja %d avisos, quiero 1", len(rows))
	}
	if n := rows[0]; n.ProjectID != nil || n.Count != 1 || !strings.HasSuffix(n.Title, "organización @equipo") {
		t.Errorf("aviso inesperado: proyecto %v, cuenta %d, título %q", n.ProjectID, n.Count, n.Title)
	}
	dani, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "dani", DisplayName: "Dani"})
	if err != nil {
		t.Fatal(err)
	}
	e.cpost(t, "/orgs/equipo/miembros", url.Values{"usuario": {"dani"}, "rol": {"contributor"}})
	if got, err := e.q.ListInbox(ctx, store.ListInboxParams{UserID: dani.ID, MaxFilas: 50}); err != nil || len(got) != 1 {
		t.Errorf("las altas repetidas gastaron el cupo: dani tiene %d avisos (%v)", len(got), err)
	}
	// desde el aviso se puede denunciar y bloquear a quien añadió
	owner := e.cookie
	e.cookie = e.loginAs(t, "beto")
	expect(t, e.get(t, "/para-mirar"), 200, `/reportar"`, `/bloquear"`, "Bloquear a @")
	e.cookie = owner

	// a quien bloqueó al que añade no le llega nada
	caro, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "caro", DisplayName: "Caro"})
	if err != nil {
		t.Fatal(err)
	}
	var detail map[string]string
	if err := json.Unmarshal(rows[0].Detail, &detail); err != nil {
		t.Fatal(err)
	}
	by, err := e.q.GetUserByHandle(ctx, detail["por"])
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.BlockUser(ctx, store.BlockUserParams{BlockerID: caro.ID, BlockedID: by.ID}); err != nil {
		t.Fatal(err)
	}
	e.cpost(t, "/orgs/equipo/miembros", url.Values{"usuario": {"caro"}, "rol": {"contributor"}})
	rows, err = e.q.ListInbox(ctx, store.ListInboxParams{UserID: caro.ID, MaxFilas: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Errorf("caro bloqueó a quien añade y le llegaron %d avisos", len(rows))
	}
}

// La propuesta de ser dueña avisa también a quien ya era miembro; insistir no repite, tras rechazarla la siguiente vuelve a avisar
// hasta el tope, y a quien bloqueó al que propone no le llega.
func TestAvisoDePropuestaDeDuena(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	bus := live.NewBus()
	e.srv.SetVivo(notify.New(e.q, nil, bus), bus, nil)
	ctx := context.Background()
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	org := mustOrg(t, e)
	ana, betoCookie := e.loginAs(t, "ana"), e.loginAs(t, "beto")
	propose := func() {
		t.Helper()
		e.cookie = ana
		e.cpost(t, "/orgs/equipo/miembros/"+beto.ID.String()+"/rol", url.Values{"rol": {"owner"}})
		if _, err := e.q.GetOwnerOffer(ctx, store.GetOwnerOfferParams{OrgID: org.ID, UserID: beto.ID}); err != nil {
			t.Fatalf("no quedó la propuesta: %v", err)
		}
	}
	reject := func() {
		t.Helper()
		e.cookie = betoCookie
		e.cpost(t, "/orgs/equipo/ser-duena", url.Values{"respuesta": {"rechazar"}})
	}
	notices := func(user uuid.UUID) int {
		t.Helper()
		rows, err := e.q.ListInbox(ctx, store.ListInboxParams{UserID: user, MaxFilas: 50})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, r := range rows {
			if !strings.Contains(r.Body, "te propone ser dueño") {
				continue
			}
			if r.ProjectID != nil || r.Href != "/orgs" || !strings.HasSuffix(r.Title, "organización @equipo") {
				t.Errorf("aviso inesperado: proyecto %v, enlace %q, título %q", r.ProjectID, r.Href, r.Title)
			}
			n++
		}
		return n
	}

	e.cookie = ana
	e.cpost(t, "/orgs/equipo/miembros", url.Values{"usuario": {"beto"}, "rol": {"owner"}})
	if n := notices(beto.ID); n != 1 {
		t.Fatalf("al sumarlo como dueño: %d avisos, quiero 1", n)
	}
	propose()
	if n := notices(beto.ID); n != 1 {
		t.Errorf("insistir con la propuesta pendiente: %d avisos, quiero 1", n)
	}
	reject()
	propose()
	if n := notices(beto.ID); n != 2 {
		t.Errorf("proponer tras un rechazo: %d avisos, quiero 2", n)
	}
	reject()
	propose()
	reject()
	propose()
	if n := notices(beto.ID); n != 3 {
		t.Errorf("tope por organización y persona: %d avisos, quiero 3", n)
	}

	caro, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "caro", DisplayName: "Caro"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.BlockUser(ctx, store.BlockUserParams{BlockerID: caro.ID, BlockedID: mustUser(t, e, "ana").ID}); err != nil {
		t.Fatal(err)
	}
	e.cookie = ana
	e.cpost(t, "/orgs/equipo/miembros", url.Values{"usuario": {"caro"}, "rol": {"owner"}})
	if n := notices(caro.ID); n != 0 {
		t.Errorf("caro bloqueó a quien propone y le llegaron %d avisos", n)
	}
}
