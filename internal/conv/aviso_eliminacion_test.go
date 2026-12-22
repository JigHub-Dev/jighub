package conv_test

import (
	"context"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// El aviso de una eliminación pedida es de seguridad: sale con las menciones apagadas y el proyecto en «silencio» (D111).
func TestElAvisoDeEliminacionPedidaNoSeApaga(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO notification_prefs (user_id, email, email_off_kinds) VALUES ($1, 'ana@example.com', '{mencion,respuesta}')`, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO project_subscriptions (user_id, project_id, level) VALUES ($1, $2, 'silencio')`, e.ana.ID, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"reply", conv.NoticePurgeRequest} {
		if err := e.q.InsertNotice(ctx, store.InsertNoticeParams{RecipientUserID: &e.ana.ID, ProjectID: e.proj.ID, Kind: kind, SubjectKind: "land", SubjectKey: "3", FromName: "beto"}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := e.q.ListPendingNoticeMail(ctx, 100)
	if err != nil || len(rows) != 1 || rows[0].Kind != conv.NoticePurgeRequest {
		t.Fatalf("pendientes: %v %+v", err, rows)
	}
}
