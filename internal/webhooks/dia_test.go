package webhooks_test

import (
	"strings"
	"testing"

	"jighub/internal/webhooks"
)

// Pasado el tope diario del dueño no sale nada más: queda anotado en la entrega y el webhook no se pausa.
func TestTopeDiarioDeEntregas(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	s := webhooks.New(e.q, webhooks.Config{MasterKey: []byte("0123456789abcdef0123456789abcdef"), BaseURL: "https://hub.example.com", AllowPrivate: true, PerOwnerPerDay: 2})
	s.Inline = true
	h, _, err := s.Create(e.ctx, webhooks.Scope{OrgID: e.org.ID}, nil, webhooks.Input{Name: "h", URL: r.srv.URL, Events: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	var last webhooks.Delivery
	for range 3 {
		if last, err = s.SendPing(e.ctx, h.ID, e.org, &e.p, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	if r.count() != 2 {
		t.Fatalf("salieron %d", r.count())
	}
	d, err := e.q.GetDelivery(e.ctx, last.ID)
	if err != nil || d.State != "failed" || !strings.Contains(d.Error, "tope de 2 entregas") {
		t.Fatalf("la tercera: %q %q %v", d.State, d.Error, err)
	}
}
