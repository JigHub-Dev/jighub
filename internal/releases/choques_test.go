package releases_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

func clashEnv(t *testing.T, jig releases.Jig, mj trunks.Jig) (context.Context, store.Project, conv.Project, trunks.Actor, *releases.Service) {
	t.Helper()
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	who := trunks.Actor{Kind: "user", ID: &ana.ID, Name: "ana", ResponsibleID: &ana.ID}
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	return ctx, p, cp, who, releases.New(q, jig, trunks.New(q, mj), nil, t.TempDir())
}

// atOnce corre f n veces a la vez y devuelve cuántas salieron bien; las demás tienen que ser un aviso para la persona.
func atOnce(t *testing.T, n int, f func(int) error) (ok int) {
	t.Helper()
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = f(i)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !releases.IsUserError(err):
			t.Errorf("fallo sin explicar: %v", err)
		}
	}
	return ok
}

// Dos personas que crean o publican la misma etiqueta a la vez: entra una, la otra se entera y el marcador apunta a la que entró.
func TestSameTagAtOnce(t *testing.T) {
	mj := &markJig{}
	ctx, p, cp, who, svc := clashEnv(t, fakeJig{}, mj)

	if n := atOnce(t, 6, func(i int) error {
		_, err := svc.Create(ctx, p, cp, who, 8, releases.Input{Tag: "v1", Tx: uint64(i + 1), Publish: i%2 == 0})
		return err
	}); n != 1 {
		t.Fatalf("altas de la misma etiqueta que entraron: %d", n)
	}
	rel, err := svc.Get(ctx, p.ID, "v1")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range mj.markers {
		if m.Name == "v1" && (rel.Draft || m.Tx != rel.Tx) {
			t.Fatalf("marcador en @%d y versión en @%d (borrador: %v)", m.Tx, rel.Tx, rel.Draft)
		}
	}

	if _, err := svc.Create(ctx, p, cp, who, 8, releases.Input{Tag: "v2", Tx: 2}); err != nil {
		t.Fatal(err)
	}
	if n := atOnce(t, 4, func(int) error {
		_, err := svc.Publish(ctx, p, cp, who, "v2")
		return err
	}); n != 1 {
		t.Fatalf("publicaciones del mismo borrador que entraron: %d", n)
	}
}

// Dos cambios a la vez sobre campos distintos de una versión no se pisan.
func TestUpdateDifferentFieldsAtOnce(t *testing.T) {
	ctx, p, cp, who, svc := clashEnv(t, fakeJig{}, &markJig{})
	if _, err := svc.Create(ctx, p, cp, who, 8, releases.Input{Tag: "v1", Title: "antes", Publish: true}); err != nil {
		t.Fatal(err)
	}
	title, notes, pre := "después", "notas nuevas", true
	if n := atOnce(t, 3, func(i int) (err error) {
		switch i {
		case 0:
			_, err = svc.Update(ctx, p, who, "v1", &title, nil, nil)
		case 1:
			_, err = svc.Update(ctx, p, who, "v1", nil, &notes, nil)
		default:
			_, err = svc.Update(ctx, p, who, "v1", nil, nil, &pre)
		}
		return err
	}); n != 3 {
		t.Fatalf("cambios que entraron: %d", n)
	}
	if rel, err := svc.Get(ctx, p.ID, "v1"); err != nil || rel.Title != title || rel.NotesMD != notes || !rel.Prerelease {
		t.Fatalf("se pisaron: %+v %v", rel, err)
	}
}

// cutJig corta la petición justo cuando jig ya puso el marcador.
type cutJig struct {
	*markJig
	cut context.CancelFunc
}

func (c cutJig) MarkCreate(ctx context.Context, project, name, kind string, tx uint64, reason, by string) error {
	defer c.cut()
	return c.markJig.MarkCreate(ctx, project, name, kind, tx, reason, by)
}

func TestCutAfterMarkerKeepsRelease(t *testing.T) {
	cut, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx, p, cp, who, svc := clashEnv(t, fakeJig{}, cutJig{&markJig{}, cancel})
	if _, err := svc.Create(cut, p, cp, who, 8, releases.Input{Tag: "v1", Publish: true}); err != nil {
		t.Fatal(err)
	}
	if rel, err := svc.Get(ctx, p.ID, "v1"); err != nil || rel.Draft {
		t.Fatalf("el marcador quedó sin versión: %+v %v", rel, err)
	}
}

// onEOF corre hook cuando el archivo terminó de llegar.
type onEOF struct {
	r    io.Reader
	hook func()
}

func (o *onEOF) Read(b []byte) (int, error) {
	n, err := o.r.Read(b)
	if errors.Is(err, io.EOF) && o.hook != nil {
		o.hook()
		o.hook = nil
	}
	return n, err
}

// El tope de cantidad se respeta aunque otra subida entre mientras esta llega.
func TestAttachmentCountWhileUploading(t *testing.T) {
	ctx, p, cp, who, svc := clashEnv(t, fakeJig{}, &markJig{})
	rel, err := svc.Create(ctx, p, cp, who, 3, releases.Input{Tag: "v1", Tx: 3})
	if err != nil {
		t.Fatal(err)
	}
	slow := &onEOF{r: bytes.NewReader([]byte("a")), hook: func() {
		if _, err := svc.AddAttachmentLimits(ctx, p, rel, who, "otro.bin", bytes.NewReader([]byte("b")), 10, 10, 1); err != nil {
			t.Errorf("la otra subida: %v", err)
		}
	}}
	if _, err := svc.AddAttachmentLimits(ctx, p, rel, who, "lento.bin", slow, 10, 10, 1); !releases.IsUserError(err) {
		t.Fatalf("pasó del tope de cantidad: %v", err)
	}
	if list, _ := svc.Attachments(ctx, rel.ID); len(list) != 1 {
		t.Fatalf("adjuntos: %d", len(list))
	}
}

type brokenJig struct{ fakeJig }

func (brokenJig) Tree(context.Context, string, uint64, string) (jigd.Tree, error) {
	return jigd.Tree{}, errors.New("open /var/lib/jigd/secreto: permission denied")
}

// Lo que dijo jig o el disco no llega a quien mira la versión.
func TestBuildErrorHidesServerPaths(t *testing.T) {
	ctx, p, cp, who, svc := clashEnv(t, brokenJig{}, &markJig{})
	rel, err := svc.Create(ctx, p, cp, who, 3, releases.Input{Tag: "v1", Tx: 3, Publish: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.StartBuild(p, rel, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	assets, _ := svc.Assets(ctx, rel.ID)
	if len(assets) == 0 {
		t.Fatal("sin archivos")
	}
	for _, a := range assets {
		if a.State != "failed" || a.Error == "" || strings.Contains(a.Error, "/var/lib") {
			t.Fatalf("archivo: %s %q", a.State, a.Error)
		}
	}
}
