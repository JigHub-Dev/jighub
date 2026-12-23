package apiusage

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestSoloSeReconocenLosProgramasPropios(t *testing.T) {
	for _, c := range []struct {
		agent, client, version string
		ok                     bool
	}{
		{"jighub-terminal/303", ClientJh, "303", true},
		{"jighub-terminal/303-r2 (extra)", ClientJh, "303-r2", true},
		{"jighub-terminal", ClientJh, "", true}, // un jh anterior a mandar su versión
		{"jig", ClientJig, "", true},
		{"jig-runner", ClientJig, "", true},
		{"jig/302", ClientJig, "302", true},
		{"jig/<script>", ClientJig, "", true},
		{"jigd", "", "", false},
		{"Mozilla/5.0", "", "", false},
		{"", "", "", false},
	} {
		client, version, ok := ParseClient(c.agent)
		if client != c.client || version != c.version || ok != c.ok {
			t.Errorf("%q: %q %q %v", c.agent, client, version, ok)
		}
	}
}

func TestLaVersionDeClienteSeApuntaPorCuentaYPrograma(t *testing.T) {
	r, db := recorder()
	ctx := context.Background()
	user, other := uuid.New(), uuid.New()

	r.SeeClient(marked(uuid.New(), user), "jighub-terminal/302")
	r.SeeClient(marked(uuid.New(), user), "jighub-terminal/303")
	r.SeeClient(marked(uuid.New(), user), "jighub-terminal") // no decirla no borra la sabida
	r.SeeClient(marked(uuid.New(), user), "curl/8")
	_, anon := Marked(ctx)
	r.SeeClient(anon, "jighub-terminal/303")
	renewing, m := Marked(ctx)
	IdentifyRenewal(renewing, other)
	r.SeeClient(m, "jig-runner")

	db.err = errors.New("sin base")
	if err := r.Flush(ctx); err == nil {
		t.Fatal("el fallo se devuelve")
	}
	db.err = nil
	if err := r.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	got := map[uuid.UUID]clientRow{}
	for _, row := range db.clients {
		got[row.UserID] = row
	}
	if len(db.clients) != 2 || got[user].Client != ClientJh || got[user].Version != "303" || got[other].Client != ClientJig || got[other].Version != "" {
		t.Fatalf("%+v", db.clients)
	}
	if len(db.rows) != 0 {
		t.Errorf("renovar la sesión no cuenta como uso de la API: %+v", db.rows)
	}
}
