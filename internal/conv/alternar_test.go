package conv

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

func TestAlternarEtiquetaSeAnula(t *testing.T) {
	now := time.Now()
	actor := Actor{Kind: "user", Name: "ana"}
	last := store.ConvEvent{Kind: "labeled", ActorKind: "user", ActorName: "ana", Data: []byte(`{"label":"bug"}`), CreatedAt: pgtype.Timestamptz{Time: now, Valid: true}}
	data := map[string]any{"label": "bug"}
	if !cancels(last, actor, "unlabeled", data, now) {
		t.Error("quitar lo recién puesto se anula")
	}
	for name, bad := range map[string]bool{
		"otra etiqueta": cancels(last, actor, "unlabeled", map[string]any{"label": "ux"}, now),
		"otra persona":  cancels(last, Actor{Kind: "user", Name: "eva"}, "unlabeled", data, now),
		"tarde":         cancels(last, actor, "unlabeled", data, now.Add(toggleWindow+time.Second)),
		"lo mismo":      cancels(last, actor, "labeled", data, now),
	} {
		if bad {
			t.Errorf("%s: no debe anularse", name)
		}
	}
}
