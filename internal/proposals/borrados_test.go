package proposals_test

import (
	"testing"

	"jighub/internal/proposals"
)

// Un archivo borrado no guarda contenido (new_content NULL): la propuesta se sigue pudiendo leer, igual que una vaciada.
func TestPropuestaQueBorraArchivosSeLee(t *testing.T) {
	ctx, svc, p, _, ana, _, pool := newEnv(t)
	pr, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Quita main.go", Files: []proposals.FileInput{{Path: "main.go", Delete: true}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, vaciar := range []bool{false, true} {
		if vaciar {
			if _, err := pool.Exec(ctx, "UPDATE proposal_changes SET new_content = NULL"); err != nil {
				t.Fatal(err)
			}
		}
		changes, err := svc.Changes(ctx, pr, 0)
		if err != nil || len(changes) != 1 || changes[0].Size != 0 {
			t.Fatalf("vaciada=%v: %+v %v", vaciar, changes, err)
		}
	}
}
