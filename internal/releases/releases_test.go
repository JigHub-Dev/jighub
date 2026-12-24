package releases_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

type fakeJig struct{}

var tree = map[string]string{"README.md": "# app\n", "src/main.go": "package main\n", "src/lib/util.go": "package lib\n", "bin/run.sh": "#!/bin/sh\n"}

func (fakeJig) Tree(_ context.Context, _ string, tx uint64, path string) (jigd.Tree, error) {
	t := jigd.Tree{Tx: tx, Path: path}
	seen := map[string]bool{}
	prefix := path
	if prefix != "" {
		prefix += "/"
	}
	for p, c := range tree {
		if !strings.HasPrefix(p, prefix) {
			continue
		}
		rest := strings.TrimPrefix(p, prefix)
		name, _, nested := strings.Cut(rest, "/")
		if seen[name] {
			continue
		}
		seen[name] = true
		hash := "h:" + prefix + name
		e := jigd.TreeEntry{Name: name, Path: prefix + name, Kind: "file", Size: int64(len(c)), Mode: "0644", Hash: &hash}
		if strings.HasPrefix(e.Path, "bin/") {
			e.Mode = "0755"
		}
		if nested {
			e.Kind, e.Hash = "dir", nil
		}
		t.Entries = append(t.Entries, e)
	}
	return t, nil
}
func (fakeJig) Blobs(_ context.Context, _ string, _ uint64, hashes []string) (map[string][]byte, error) {
	out := map[string][]byte{}
	for _, h := range hashes {
		out[h] = []byte(tree[strings.TrimPrefix(h, "h:")])
	}
	return out, nil
}
func (fakeJig) StreamContent(_ context.Context, _ string, _ uint64, path string, w io.Writer) (int64, error) {
	n, err := io.WriteString(w, tree[path])
	return int64(n), err
}

// markJig guarda los marcadores que crea (P2) y no tiene troncos (P1).
type markJig struct{ markers []jigd.MarkerInfo }

func (*markJig) Trunks(context.Context, string) (jigd.TrunksResult, error) {
	return jigd.TrunksResult{}, nil
}
func (*markJig) TrunkCreate(context.Context, string, jigd.TrunkCreateInput) error { return nil }
func (*markJig) TrunkClose(context.Context, string, jigd.TrunkCloseInput) error   { return nil }
func (m *markJig) Markers(context.Context, string) (jigd.MarkersResult, error) {
	return jigd.MarkersResult{Markers: m.markers}, nil
}
func (m *markJig) MarkCreate(_ context.Context, _, name, kind string, tx uint64, _, by string) error {
	for _, x := range m.markers {
		if x.Name == name {
			return &jigd.Error{Code: "Conflict", Message: "el nombre ya se usó"}
		}
	}
	m.markers = append(m.markers, jigd.MarkerInfo{Name: name, Kind: kind, Tx: tx, CreatedBy: by})
	return nil
}
func (m *markJig) MarkDelete(context.Context, string, string, string, string) error       { return nil }
func (m *markJig) MarkMove(context.Context, string, string, uint64, string, string) error { return nil }

func TestReleaseSummaryAndAssets(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	at := pgtype.Timestamptz{Time: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), Valid: true}
	add := func(tx int64, kind, agent, task, motive string, of *int64, human string) {
		h := &human
		if human == "" {
			h = nil
		}
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: kind, OfTx: of, Agent: agent, Human: h, Motive: motive, Task: task, Folder: "f", LandedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	two := int64(2)
	add(1, "import", "jigd", "", "importado", nil, "")
	add(2, "land", "robot-a", "Login", "formulario de entrada", nil, "carmen")
	add(3, "land", "robot-a", "Login", "validación", nil, "carmen")
	add(4, "land", "robot-b", "Informes", "exportar csv", nil, "")
	add(5, "revert", "jigd", "", "reversión de @2", &two, "")
	add(6, "land", "robot-b", "", "arreglo suelto", nil, "")

	cs := conv.New(pool, q)
	ls := labels.New(q, cs)
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	bug, err := ls.Create(ctx, cp, false, labels.Input{Name: "mejora", Color: "00aa55"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ls.Apply(ctx, conv.Subject{Project: cp, Kind: "land", Key: "4"}, bug.ID, conv.User(ana.ID, "ana")); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	mj := &markJig{}
	tr := trunks.New(q, mj)
	svc := releases.New(q, fakeJig{}, tr, ls, dir)
	who := trunks.Actor{Kind: "user", ID: &ana.ID, Name: "ana", ResponsibleID: &ana.ID}

	// Primera versión: todo lo que hay hasta @4.
	r1, err := svc.Create(ctx, p, cp, who, 6, releases.Input{Tag: "v0.1", Title: "Primera", Notes: "Notas.", Tx: 4, Publish: true})
	if err != nil {
		t.Fatal(err)
	}
	if r1.Draft || r1.Summary.Total != 3 || r1.Summary.Reverted != 1 || len(r1.Summary.Tasks) != 2 || r1.Summary.Tasks[0].Task != "Login" || len(r1.Summary.Labels) != 1 || r1.Summary.Labels[0].Name != "mejora" {
		t.Fatalf("resumen v0.1: %+v", r1.Summary)
	}
	if len(r1.Summary.Agents) != 2 || len(r1.Summary.People) != 1 || r1.Summary.People[0].Name != "carmen" || r1.Summary.People[0].Changes != 2 {
		t.Fatalf("agentes y personas: %+v %+v", r1.Summary.Agents, r1.Summary.People)
	}
	// Segunda: solo lo nuevo desde v0.1, sin la reversión ni el import.
	r2, err := svc.Create(ctx, p, cp, who, 6, releases.Input{Tag: "v0.2", Tx: 6, Publish: true})
	if err != nil || r2.PrevTag != "v0.1" || r2.Title != "v0.2" || r2.Summary.Total != 1 || r2.Summary.Tasks[0].Task != "" {
		t.Fatalf("v0.2: %+v %v", r2, err)
	}
	if _, err := svc.Create(ctx, p, cp, who, 6, releases.Input{Tag: "v0.2", Tx: 6}); !releases.IsUserError(err) {
		t.Fatalf("una etiqueta repetida se rechaza: %v", err)
	}
	for _, bad := range []string{"verde", "12", "V1", "con espacio"} {
		if _, err := svc.Create(ctx, p, cp, who, 6, releases.Input{Tag: bad, Tx: 6}); err == nil {
			t.Fatalf("debía rechazar la etiqueta %q", bad)
		}
	}
	if _, err := svc.Create(ctx, p, cp, who, 6, releases.Input{Tag: "futura", Tx: 99}); !releases.IsUserError(err) {
		t.Fatalf("un @N que no existe: %v", err)
	}
	// Las etiquetas fijas son marcadores de jig, fijos, en el @N de cada versión.
	ms, _ := tr.Markers(ctx, p, trunks.PrincipalState{Tip: 6})
	if len(ms) != 2 || ms[0].Name != "v0.2" || ms[0].Kind != "fixed" || ms[0].Tx != 6 || ms[1].Name != "v0.1" || ms[1].Tx != 4 {
		t.Fatalf("marcadores de las versiones: %+v", ms)
	}
	latest, _ := svc.Latest(ctx, p.ID)
	if latest == nil || latest.Tag != "v0.2" {
		t.Fatalf("última versión: %+v", latest)
	}

	// Archivos: tar.gz y zip con su suma, y reproducibles.
	mtime := at.Time
	if err := svc.StartBuild(p, r1, mtime); err != nil {
		t.Fatal(err)
	}
	var assets []releases.Asset
	for i := 0; i < 100; i++ {
		assets, _ = svc.Assets(ctx, r1.ID)
		if len(assets) == 2 && assets[0].State == "ready" && assets[1].State == "ready" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(assets) != 2 || assets[0].State != "ready" || assets[1].State != "ready" {
		t.Fatalf("archivos: %+v", assets)
	}
	for _, a := range assets {
		f, got, err := svc.OpenAsset(ctx, p, r1, a.Name)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(f)
		f.Close()
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != got.SHA256 || int64(len(raw)) != got.Size {
			t.Fatalf("%s: la suma o el tamaño no coinciden", a.Name)
		}
		var names []string
		var exec bool
		switch a.Format {
		case "tar.gz":
			if a.Name != "app-v0.1.tar.gz" {
				t.Fatalf("nombre: %s", a.Name)
			}
			gz, err := gzip.NewReader(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			tr := tar.NewReader(gz)
			for {
				h, err := tr.Next()
				if err != nil {
					break
				}
				names = append(names, h.Name)
				if h.Name == "app-v0.1/bin/run.sh" && h.Mode == 0o755 {
					exec = true
				}
				if !h.ModTime.Equal(mtime) {
					t.Fatalf("fecha del tar: %v", h.ModTime)
				}
			}
		case "zip":
			zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range zr.File {
				names = append(names, f.Name)
				if f.Name == "app-v0.1/bin/run.sh" && f.Mode()&0o111 != 0 {
					exec = true
				}
			}
		}
		joined := strings.Join(names, " ")
		for _, want := range []string{"app-v0.1/README.md", "app-v0.1/src/main.go", "app-v0.1/src/lib/util.go", "app-v0.1/bin/run.sh"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("%s: falta %s en %v", a.Format, want, names)
			}
		}
		if !exec {
			t.Fatalf("%s: run.sh perdió el permiso de ejecución", a.Format)
		}
	}
	// Si el archivo se pierde del disco, Rebuild lo vuelve a hacer con los mismos bytes (la suma no cambia).
	tgz := assets[0]
	if tgz.Format != "tar.gz" {
		tgz = assets[1]
	}
	if err := os.Remove(filepath.Join(dir, "releases", p.ID.String(), r1.ID.String(), tgz.Name)); err != nil {
		t.Fatal(err)
	}
	if err := svc.Rebuild(ctx, p, r1, mtime); err != nil {
		t.Fatal(err)
	}
	var again releases.Asset
	for i := 0; i < 100; i++ {
		as, _ := svc.Assets(ctx, r1.ID)
		for _, a := range as {
			if a.Format == "tar.gz" {
				again = a
			}
		}
		if again.State == "ready" && !svc.Building(r1.ID) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if again.State != "ready" || again.SHA256 != tgz.SHA256 {
		t.Fatalf("la reconstrucción cambió la suma: %s -> %s (%s)", tgz.SHA256, again.SHA256, again.State)
	}
}
