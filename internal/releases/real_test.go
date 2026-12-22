package releases_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/labels"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// TestReleaseAndTrunksAgainstRealJigd publica una versión contra un jigd real: la etiqueta queda como marcador fijo de jig, los
// archivos tar.gz y zip traen el árbol de ese @N, y la tabla de troncos se arma con lo que jig cuenta.
func TestReleaseAndTrunksAgainstRealJigd(t *testing.T) {
	jd := jigdtest.Start(t)
	// Un binario y un archivo grande: no llegan en línea y se leen por su blob.
	files := map[string]string{"README.md": "# app\n", "src/main.go": "package main\n", "datos.bin": "a\x00b", "grande.txt": strings.Repeat("x\n", 2<<20)}
	name := jd.NewProject(files)
	jd.Land(name, "", "después de la versión", map[string]string{"despues.txt": "no va en v1.0\n"})

	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: name, Visibility: "public"})
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	c := jigd.New(jd.Socket)
	tr := trunks.New(q, c)
	svc := releases.New(q, c, tr, labels.New(q, conv.New(pool, q)), t.TempDir())
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	who := trunks.Actor{Kind: "user", ID: &ana.ID, Name: "ana", ResponsibleID: &ana.ID}

	rel, err := svc.Create(ctx, p, cp, who, 2, releases.Input{Tag: "v1.0", Title: "Primera", Tx: 1, Publish: true})
	if err != nil {
		t.Fatal(err)
	}
	ms, err := tr.Markers(ctx, p, trunks.PrincipalState{Tip: 2})
	if err != nil || len(ms) == 0 || ms[0].Name != "v1.0" || ms[0].Kind != "fixed" || ms[0].Tx != 1 {
		t.Fatalf("el marcador de la versión: %+v %v", ms, err)
	}
	if err := svc.StartBuild(p, rel, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	var assets []releases.Asset
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		assets, _ = svc.Assets(ctx, rel.ID)
		if len(assets) == 2 && assets[0].State == "ready" && assets[1].State == "ready" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("archivos: %+v", assets)
		}
	}
	for _, a := range assets {
		f, _, err := svc.OpenAsset(ctx, p, rel, a.Name)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		got := unpack(t, a.Name, raw)
		if len(got) != len(files) {
			t.Fatalf("%s trae %d archivos, esperaba %d", a.Name, len(got), len(files))
		}
		for path, body := range files {
			if found := got["app-v1.0/"+path]; found != body {
				t.Fatalf("%s: %s trae %d bytes, esperaba %d", a.Name, path, len(found), len(body))
			}
		}
	}

	// La tabla de troncos con lo que jig da: pendiente de injertar, cupo y cierre.
	if err := tr.Create(ctx, p, who, trunks.CreateInput{Name: "v1", Purpose: "versión uno", Origin: "principal@1"}); err != nil {
		t.Fatal(err)
	}
	jd.Land(name, "v1", "arreglo en v1", map[string]string{"parche.txt": "p\n"})
	list, ov, _, err := tr.List(ctx, p, trunks.PrincipalState{Tip: 2})
	if err != nil || ov.Open != 2 || ov.Max < 2 || len(list) != 2 || !list[0].Principal || list[1].Name != "v1" || list[1].State != "open" || list[1].Tip != 2 || list[1].OriginTx != 1 || list[1].Ahead != 1 {
		t.Fatalf("lista: %+v %+v %v", list, ov, err)
	}
}

// unpack devuelve los archivos (ruta → contenido) de un tar.gz o un zip.
func unpack(t *testing.T, name string, raw []byte) map[string]string {
	t.Helper()
	out := map[string]string{}
	add := func(path string, r io.Reader) {
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		out[path] = string(b)
	}
	if strings.HasSuffix(name, ".zip") {
		z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range z.File {
			if f.FileInfo().IsDir() {
				continue
			}
			r, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			add(f.Name, r)
			r.Close()
		}
		return out
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			add(h.Name, tr)
		}
	}
}
