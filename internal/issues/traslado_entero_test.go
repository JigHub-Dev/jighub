package issues_test

import (
	"context"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Lo que falle después de guardar el traslado no deja el original abierto: ya no hay cómo repetirlo y su dirección lleva al nuevo.
func TestElOriginalSeCierraAunqueFalleSuRastro(t *testing.T) {
	for _, evento := range []string{"transferred_in", "closed", "transferred_out"} {
		t.Run(evento, func(t *testing.T) {
			e := setup(t)
			ctx := conv.WithReadable(context.Background(), readsAll)
			_, ocp := e.second(t)
			ana := conv.User(e.ana.ID, "ana")
			src, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Se mueve"})
			if err != nil {
				t.Fatal(err)
			}
			for _, q := range []string{
				`CREATE FUNCTION sin_evento() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'sin evento'; END $$`,
				`CREATE TRIGGER sin_evento BEFORE INSERT ON conv_events FOR EACH ROW WHEN (NEW.kind = '` + evento + `') EXECUTE FUNCTION sin_evento()`,
			} {
				if _, err := e.pool.Exec(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			res, err := e.svc.Transfer(ctx, e.cp, src.Number, ocp, ana)
			if err != nil || res.Issue.Number != 1 {
				t.Fatalf("el traslado ya está hecho: %+v %v", res.Issue, err)
			}
			if got, err := e.svc.Get(ctx, e.cp, src.Number); err != nil || got.Open() || got.CloseReason != issues.NotPlanned {
				t.Fatalf("el original queda cerrado: %+v %v", got, err)
			}
		})
	}
}
