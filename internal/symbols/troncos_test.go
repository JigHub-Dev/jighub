package symbols_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

// Que jig esté ocupado no es culpa del archivo: el índice de un tronco no puede recordarlo como ilegible.
func TestTrunkOcupadoNoMarcaElArchivo(t *testing.T) {
	ctx := context.Background()
	busy := true
	fj := fakejigd.New(t, fakejigd.Repo{Project: "jig",
		Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t", Files: map[string]string{"a.go": "package a\n\nfunc F() {}\n"}}},
		Answer: func(op string, _ map[string]any) (any, *jigd.Error, bool) {
			if busy && op == "cat" {
				return nil, &jigd.Error{Code: "Busy", Message: "al tope"}, true
			}
			return nil, nil, false
		}})
	fj.Client.RetryPause(time.Millisecond)
	s := &symbols.Service{JD: fj.Client}
	p := store.Project{ID: uuid.New(), JigdProject: "jig"} // lo guardado de un tronco va por proyecto

	if _, err := s.Trunk(ctx, p, "v1", 1, time.Minute); err == nil {
		t.Fatal("con jig al tope: quería un error")
	}
	busy = false
	ix, err := s.Trunk(ctx, p, "v1", 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if ix.Cover.Skipped != 0 || len(ix.Defs("F", 10)) != 1 {
		t.Fatalf("saltados %d, definiciones %v", ix.Cover.Skipped, ix.Defs("F", 10))
	}
}
