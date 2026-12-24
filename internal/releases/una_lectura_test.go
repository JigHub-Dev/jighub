package releases_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"io/fs"
	"maps"
	"strings"
	"testing"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/releases"
)

// packed es lo que un empaquetado dice de una entrada: tipo, permisos y contenido (o destino de un enlace).
type packed struct {
	kind byte // d | l | f
	perm fs.FileMode
	body string
}

// readsJig cuenta las veces que se pide cada contenido, y con cuántas llamadas.
type readsJig struct {
	files map[string]packed
	reads map[string]int
	calls *int
}

func (j readsJig) Tree(_ context.Context, _ string, tx uint64, path string) (jigd.Tree, error) {
	t := jigd.Tree{Tx: tx, Path: path}
	for p, f := range j.files {
		dir, name := "", p
		if i := strings.LastIndexByte(p, '/'); i >= 0 {
			dir, name = p[:i], p[i+1:]
		}
		if dir != path {
			continue
		}
		hash := "h:" + p
		e := jigd.TreeEntry{Name: name, Path: p, Size: int64(len(f.body)), Hash: &hash}
		switch f.kind {
		case 'd':
			e.Kind, e.Mode, e.Hash = "dir", "0755", nil
		case 'l':
			e.Kind = "symlink"
		default:
			e.Kind, e.Mode = "file", "0640" // jig guarda los permisos tal cual; el empaquetado los iguala
			if f.perm&0o111 != 0 {
				e.Mode = "0750"
			}
		}
		t.Entries = append(t.Entries, e)
	}
	return t, nil
}

func (j readsJig) Blobs(_ context.Context, _ string, _ uint64, hashes []string) (map[string][]byte, error) {
	*j.calls++
	out := map[string][]byte{}
	for _, h := range hashes {
		p := strings.TrimPrefix(h, "h:")
		j.reads[p]++
		out[h] = []byte(j.files[p].body)
	}
	return out, nil
}

func (j readsJig) StreamContent(_ context.Context, _ string, _ uint64, path string, w io.Writer) (int64, error) {
	*j.calls++
	j.reads[path]++
	n, err := io.Copy(w, strings.NewReader(j.files[path].body))
	return n, err
}

// Los dos empaquetados traen el mismo árbol (contenidos, permisos, enlaces y carpetas) y cada contenido se pide a jig una vez.
func TestCadaArchivoSeLeeUnaVez(t *testing.T) {
	files := map[string]packed{
		"bin":        {'d', 0o755, ""},
		"bin/run.sh": {'f', 0o755, "#!/bin/sh\n"},
		"docs":       {'d', 0o755, ""},
		"docs/lee":   {'l', 0o777, "../README.md"},
		"README.md":  {'f', 0o644, "# app\n"},
		"grande.bin": {'f', 0o644, strings.Repeat("0123456789abcdef", (jigd.BlobsBytesPerCall+16)/16)},
		"vacio":      {'f', 0o644, ""},
	}
	jig := readsJig{files: files, reads: map[string]int{}, calls: new(int)}
	ctx, p, cp, who, svc := clashEnv(t, jig, &markJig{})
	rel, err := svc.Create(ctx, p, cp, who, 3, releases.Input{Tag: "v1", Tx: 3, Publish: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.StartBuild(p, rel, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	assets, err := svc.Assets(ctx, rel.ID)
	if err != nil || len(assets) != len(releases.Formats) {
		t.Fatalf("archivos: %+v %v", assets, err)
	}
	for _, a := range assets {
		f, _, err := svc.OpenAsset(ctx, p, rel, a.Name)
		if err != nil {
			t.Fatalf("%s: %v (%s)", a.Name, err, a.Error)
		}
		raw, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got := listPacked(t, a.Format, raw, p.Slug+"-v1/"); !maps.Equal(got, files) {
			for name := range files {
				if got[name] != files[name] {
					t.Errorf("%s: %s no salió igual (tipo %c, permisos %o, %d bytes)", a.Format, name, got[name].kind, got[name].perm, len(got[name].body))
				}
			}
			t.Fatalf("%s: %d entradas, esperaba %d", a.Format, len(got), len(files))
		}
	}
	for name, f := range files {
		if f.kind != 'd' && jig.reads[name] != 1 {
			t.Errorf("%s se leyó %d veces", name, jig.reads[name])
		}
	}
	if *jig.calls != 2 { // los pequeños juntos y el grande por trozos
		t.Errorf("%d llamadas para leer los contenidos", *jig.calls)
	}
}

func listPacked(t *testing.T, format string, raw []byte, prefix string) map[string]packed {
	t.Helper()
	out := map[string]packed{}
	add := func(name string, kind byte, perm fs.FileMode, body string) {
		if name = strings.TrimSuffix(strings.TrimPrefix(name, prefix), "/"); name != "" {
			out[name] = packed{kind, perm, body}
		}
	}
	read := func(r io.Reader) string {
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if format == "zip" {
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range zr.File {
			r, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			kind := byte('f')
			switch {
			case f.Mode().IsDir():
				kind = 'd'
			case f.Mode()&fs.ModeSymlink != 0:
				kind = 'l'
			}
			add(f.Name, kind, f.Mode().Perm(), read(r))
			r.Close()
		}
		return out
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			add(h.Name, 'd', fs.FileMode(h.Mode), "")
		case tar.TypeSymlink:
			add(h.Name, 'l', fs.FileMode(h.Mode), h.Linkname)
		default:
			add(h.Name, 'f', fs.FileMode(h.Mode), read(tr))
		}
	}
}
