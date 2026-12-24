package jigd_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// notesOf son las notas de la ficha del @tx tal como las da jig.
func notesOf(t *testing.T, c *jigd.Client, project string, tx uint64) (out []struct {
	ID       string  `json:"id"`
	Kind     string  `json:"kind"`
	Agent    string  `json:"agent"`
	ClosedBy *string `json:"closed_by"`
}) {
	t.Helper()
	show, err := c.Show(context.Background(), project, tx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(show.PostNotes)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Por el socket la nota sale a nombre de quien se diga, y resolver el reparo la cierra.
func TestRealNotaPorElSocket(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Create("notas", map[string]string{"a.txt": "a\n"})
	ctx := context.Background()
	c := jigd.New(jd.Socket)
	id, err := c.Note(ctx, "notas", 1, "review-concern", "ojo con esto", "bea")
	if err != nil {
		t.Fatal(err)
	}
	if got := notesOf(t, c, "notas", 1); len(got) != 1 || got[0].ID != id || got[0].Agent != "bea" || got[0].Kind != "review-concern" || got[0].ClosedBy != nil {
		t.Fatalf("nota: %+v (id %q)", got, id)
	}
	for range 2 { // cerrar uno ya cerrado no es un error
		if err := c.ResolveNote(ctx, "notas", id, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	if got := notesOf(t, c, "notas", 1); got[0].ClosedBy == nil || *got[0].ClosedBy != "ana" {
		t.Fatalf("cierre: %+v", got)
	}
}

// Por red jig firma con el `sub` del token: es de quien revisa aunque el cuerpo diga otra cosa. En la sesión propia de una
// persona, jig desde @517 deja lo que nombre el cuerpo debajo de ella (`ana/otra`); uno anterior lo descarta.
func TestRealNotaPorRed(t *testing.T) {
	jigdtest.Binary(t)
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	keys, err := tokens.NewKeyring(ctx, q, func() []byte { b := make([]byte, 32); _, _ = rand.Read(b); return b }())
	if err != nil {
		t.Fatal(err)
	}
	jd, public, cert := netJigd(t, keys)
	jd.Create("notas", map[string]string{"a.txt": "a\n"})
	c, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: cert, Auth: scopedAuth{keys: keys, aud: public, ana: ana, grant: func(asked string) string { return asked }}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Note(ctx, "notas", 1, "review-ok", "bien", "otra"); err != nil {
		t.Fatal(err)
	}
	// Lo que manda jighub: la misma cuenta del token, que queda tal cual.
	if _, err := c.Note(ctx, "notas", 1, "info", "mío", "ana"); err != nil {
		t.Fatal(err)
	}
	got := notesOf(t, jigd.New(jd.Socket), "notas", 1)
	if len(got) != 2 || got[0].Agent != "ana" && got[0].Agent != "ana/otra" || got[1].Agent != "ana" {
		t.Fatalf("nota por red: %+v", got)
	}
}
