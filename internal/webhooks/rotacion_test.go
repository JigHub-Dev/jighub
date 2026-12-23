package webhooks_test

import (
	"testing"
	"time"

	"jighub/internal/webhooks"
)

// Recién rotado, cada entrega vale con el secreto nuevo y con el anterior; pasadas las 24 horas, solo con el nuevo.
func TestRotarElSecretoSinPerderEntregas(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	h, old, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "uno", URL: r.srv.URL, Events: []string{webhooks.LandCreated}})
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := e.s.RotateSecret(e.ctx, h.ID)
	if err != nil || fresh == old {
		t.Fatalf("rotar: %v", err)
	}
	send := func() (string, []byte) {
		e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: webhooks.LandCreated, Data: map[string]any{"tx": 1}})
		hit := r.hits[r.count()-1]
		return hit.h.Get(webhooks.HeaderSignature), hit.body
	}
	header, body := send()
	for _, secret := range []string{fresh, old} {
		if err := webhooks.Verify(secret, header, body, time.Now(), time.Minute); err != nil {
			t.Fatalf("durante el solape: %v", err)
		}
	}
	if _, err := e.pool.Exec(e.ctx, "UPDATE webhooks SET previous_secret_until = now() - interval '1 minute' WHERE id = $1", h.ID); err != nil {
		t.Fatal(err)
	}
	header, body = send()
	if err := webhooks.Verify(fresh, header, body, time.Now(), time.Minute); err != nil {
		t.Fatalf("el nuevo: %v", err)
	}
	if webhooks.Verify(old, header, body, time.Now(), time.Minute) == nil {
		t.Fatal("pasado el plazo el anterior no firma")
	}
}
