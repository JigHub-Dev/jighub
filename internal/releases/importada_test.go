package releases_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/releases"
	"jighub/internal/store"
)

// Lo ya publicado en otra instalación entra con sus fechas y su retirada, sin avisar y sin mover «la última» de aquí.
func TestPublishImported(t *testing.T) {
	ctx, p, cp, who, svc := clashEnv(t, fakeJig{}, &markJig{})
	if _, err := svc.Create(ctx, p, cp, who, 8, releases.Input{Tag: "v2", Tx: 2, Publish: true, Latest: true}); err != nil {
		t.Fatal(err)
	}
	avisos := 0
	svc.OnPublish = func(context.Context, store.Project, releases.Release) { avisos++ }
	svc.OnWithdraw = func(context.Context, store.Project, releases.Release, string, bool) { avisos++ }
	svc.OnEdit = func(context.Context, store.Project, releases.Release, string, []string) { avisos++ }
	if _, err := svc.Create(ctx, p, cp, who, 8, releases.Input{Tag: "v3", Tx: 4}); err != nil {
		t.Fatal(err)
	}
	antes := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	rel, err := svc.PublishImported(ctx, p, cp, who, "v3", releases.Origin{CreatedAt: antes, PublishedAt: antes, Latest: true, Withdrawn: "rota"})
	if err != nil {
		t.Fatal(err)
	}
	if rel.Draft || !rel.Published.Equal(antes) || !rel.CreatedAt.Equal(antes) || rel.Withdrawn.IsZero() || rel.WithdrawnReason != "rota" || rel.MarkedLatest {
		t.Fatalf("importada: %+v", rel)
	}
	if aqui, err := svc.Get(ctx, p.ID, "v2"); err != nil || !aqui.MarkedLatest {
		t.Fatalf("la última de aquí: %+v %v", aqui, err)
	}
	if avisos != 0 {
		t.Fatalf("avisos: %d", avisos)
	}
	if _, err := svc.PublishImported(ctx, p, cp, who, "v3", releases.Origin{}); !releases.IsUserError(err) {
		t.Fatalf("una publicada no se vuelve a publicar: %v", err)
	}
}
