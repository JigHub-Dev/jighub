package migrate_test

import (
	"testing"

	"jighub/internal/authz"
	"jighub/internal/migrate"
)

// El informe de lo que sigue en el origen solo lo ve quien ajusta el proyecto, y encuentra lo que quedó enlazado.
func TestStillAtOriginOnlyForWhoManages(t *testing.T) {
	e := newEnv(t)
	m := e.start(e.existing(migrate.PieceIssues))
	e.run(m.ID)
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body)
		VALUES ($1, 'issue', '1', 'comment', 'system', 'github:octo', 'https://github.com/acme/app/files/1/a.zip')`, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := e.svc.StillAtOrigin(e.ctx, authz.ActorOf(e.lector), e.get(m.ID)); err != nil || ok || len(got.Links) != 0 {
		t.Fatalf("quien no ajusta el proyecto: %v %v %+v", ok, err, got)
	}
	got, ok, err := e.svc.StillAtOrigin(e.ctx, authz.ActorOf(e.admin), e.get(m.ID))
	if err != nil || !ok {
		t.Fatalf("informe: %v %v", ok, err)
	}
	for _, l := range got.Links {
		if l.URL == "https://github.com/acme/app/files/1/a.zip" && l.File && l.Path == "/equipo/app/issues/1" {
			return
		}
	}
	t.Fatalf("no sale el adjunto: %+v", got.Links)
}
