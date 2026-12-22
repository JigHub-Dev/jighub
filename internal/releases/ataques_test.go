package releases_test

// Ataques al disco de jighub: llenar versiones con la cuota agotada, subir muchos adjuntos a la vez, enlaces en la carpeta de datos.

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/espacio"
	"jighub/internal/jigd"
	"jighub/internal/quota"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

type sinMedida struct{}

func (sinMedida) Usage(context.Context, string) (jigd.ProjectUsage, error) {
	return jigd.ProjectUsage{}, nil
}
func (sinMedida) SetProjectQuota(context.Context, string, int64) error { return nil }

type lleno struct {
	svc  *releases.Service
	p    store.Project
	cp   conv.Project
	who  trunks.Actor
	dir  string
	exec func(sql string, args ...any)
}

// conTope es un proyecto de una persona del plan gratis de la nube, con 1 MiB de tope.
func conTope(t *testing.T) lleno {
	t.Helper()
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	app := dbtest.CloudPool(t, pool)
	qs := quota.New(app, true)
	qs.StorageBaseMB = 1
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := qs.Provision(ctx, q, org.ID); err != nil {
		t.Fatal(err)
	}
	exec("UPDATE org_subscriptions SET plan_key = 'gratis' WHERE org_id = $1", org.ID)
	exec("INSERT INTO org_origins (organization_id, created_by, personal) VALUES ($1, $2, false)", org.ID, ana.ID)
	exec("INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, 'owner')", org.ID, ana.ID)
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	svc := releases.New(q, fakeJig{}, trunks.New(q, &markJig{}), nil, dir)
	svc.Storage = espacio.New(app, sinMedida{}, qs)
	return lleno{svc: svc, p: p, cp: conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"},
		who: trunks.Actor{Kind: "user", ID: &ana.ID, Name: "ana", ResponsibleID: &ana.ID}, dir: dir, exec: exec}
}

// onDisk es lo que ocupan los archivos de verdad.
func onDisk(t *testing.T, dir string) (n int64) {
	t.Helper()
	_ = filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err != nil || !e.Type().IsRegular() {
			return nil
		}
		if info, err := e.Info(); err == nil {
			n += info.Size()
		}
		return nil
	})
	return n
}

// Con el espacio lleno, publicar versión tras versión no escribe nada: la construcción real aparta sitio antes.
func TestAtaqueVersionesConElEspacioLleno(t *testing.T) {
	l := conTope(t)
	ctx := context.Background()
	draft, err := l.svc.Create(ctx, l.p, l.cp, l.who, 3, releases.Input{Tag: "v0", Tx: 3})
	if err != nil {
		t.Fatal(err)
	}
	l.exec(`INSERT INTO release_attachments (release_id, name, mime, size, sha256, storage_key, uploaded_by)
		VALUES ($1, 'relleno', 'application/octet-stream', $2, 'x', 'x', 'ana')`, draft.ID, int64(1<<20-1000))
	for _, tag := range []string{"v1", "v2", "v3"} {
		rel, err := l.svc.Create(ctx, l.p, l.cp, l.who, 3, releases.Input{Tag: tag, Tx: 3, Publish: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := l.svc.StartBuild(l.p, rel, time.Unix(0, 0)); err != nil {
			t.Fatal(err)
		}
		l.svc.Wait()
		assets, err := l.svc.Assets(ctx, rel.ID)
		if err != nil || len(assets) != len(releases.Formats) {
			t.Fatalf("%s: %+v %v", tag, assets, err)
		}
		for _, a := range assets {
			if a.State != "failed" || !strings.Contains(a.Error, "No queda espacio") {
				t.Errorf("%s: %+v", tag, a)
			}
		}
	}
	if n := onDisk(t, l.dir); n != 0 {
		t.Fatalf("se escribieron %d bytes sin sitio", n)
	}
}

// puerta avisa cuando empiezan a leerla (ya se apartó sitio) y no sigue hasta que se abre.
type puerta struct {
	*bytes.Reader
	entra chan<- struct{}
	abre  <-chan struct{}
	once  *sync.Once
}

func (p puerta) Read(b []byte) (int, error) {
	p.once.Do(func() { p.entra <- struct{}{}; <-p.abre })
	return p.Reader.Read(b)
}

// Muchas subidas a la vez: solo se leen (y se escriben) las que caben; las demás se rechazan sin tocar el disco.
func TestAtaqueSubidasEnParalelo(t *testing.T) {
	l := conTope(t)
	ctx := context.Background()
	rel, err := l.svc.Create(ctx, l.p, l.cp, l.who, 3, releases.Input{Tag: "v1", Tx: 3})
	if err != nil {
		t.Fatal(err)
	}
	const n, size = 6, 400 << 10
	entra, abre, res := make(chan struct{}, n), make(chan struct{}), make(chan error, n)
	for i := range n {
		go func() {
			r := puerta{Reader: bytes.NewReader(make([]byte, size)), entra: entra, abre: abre, once: &sync.Once{}}
			_, err := l.svc.AddAttachment(ctx, l.p, rel, l.who, "a"+uuid.NewString()+string(rune('a'+i)), r)
			res <- err
		}()
	}
	var leyendo, fuera int
	for leyendo+fuera < n {
		select {
		case <-entra:
			leyendo++
		case err := <-res:
			var full *quota.Exceeded
			if !errors.As(err, &full) {
				t.Fatalf("rechazo inesperado: %v", err)
			}
			fuera++
		case <-time.After(time.Minute):
			t.Fatalf("atascado: %d leyendo, %d rechazadas", leyendo, fuera)
		}
	}
	close(abre)
	for range leyendo {
		if err := <-res; err != nil {
			t.Errorf("una que cabía falló: %v", err)
		}
	}
	if leyendo != 2 {
		t.Errorf("se leyeron %d subidas de %d; caben 2", leyendo, n)
	}
	if used := onDisk(t, l.dir); used > 1<<20 {
		t.Errorf("en disco hay %d bytes", used)
	}
}

// Borrar y barrer solo tocan lo que hay bajo releases/<proyecto>, sin seguir enlaces.
func TestAtaqueEnlacesAlBorrarYBarrer(t *testing.T) {
	l := conTope(t)
	fuera := t.TempDir()
	vale := filepath.Join(fuera, "no-tocar.part")
	write := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-72 * time.Hour)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Dir(path), old, old); err != nil {
			t.Fatal(err)
		}
	}
	write(vale)
	root := filepath.Join(l.dir, "releases")
	huerfana, viva, ajena := uuid.New(), l.p.ID, uuid.New()
	write(filepath.Join(root, huerfana.String(), "v", "a.zip"))
	write(filepath.Join(root, viva.String(), "v", "entero"))
	write(filepath.Join(root, viva.String(), "v", "x.part"))
	old := time.Now().Add(-72 * time.Hour)
	if err := os.Chtimes(filepath.Join(root, huerfana.String()), old, old); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{filepath.Join(root, ajena.String()), filepath.Join(root, viva.String(), "v", "enlace")} {
		if err := os.Symlink(fuera, link); err != nil {
			t.Fatal(err)
		}
	}
	l.svc.SweepFiles(context.Background())
	for path, want := range map[string]bool{
		filepath.Join(root, huerfana.String()):            false,
		filepath.Join(root, viva.String(), "v", "entero"): true,
		filepath.Join(root, viva.String(), "v", "x.part"): false,
		vale: true,
	} {
		if _, err := os.Lstat(path); (err == nil) != want {
			t.Errorf("%s: existe=%v, quería %v", path, err == nil, want)
		}
	}
	l.svc.RemoveProjectFiles(ajena)
	if _, err := os.Stat(vale); err != nil {
		t.Errorf("borrar un enlace tocó lo que apunta: %v", err)
	}
	l.svc.RemoveProjectFiles(viva)
	if _, err := os.Stat(filepath.Join(root, viva.String())); err == nil {
		t.Error("los archivos del proyecto borrado siguen en disco")
	}
}
