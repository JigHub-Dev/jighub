package releases_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

func TestCleanAttachmentName(t *testing.T) {
	ok := map[string]string{"app.zip": "app.zip", "../../etc/passwd": "passwd", `C:\temp\app.exe`: "app.exe", "  informe final.pdf ": "informe final.pdf", "ñandú.tar.gz": "ñandú.tar.gz", "carpeta/": "carpeta"}
	for in, want := range ok {
		if got, err := releases.CleanAttachmentName(in); err != nil || got != want {
			t.Fatalf("%q: %q %v (quería %q)", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "..", ".", "x\x00y", "a\nb", "app.zip.sha256", "app.SHA256", strings.Repeat("a", 201), "manual\u202efdp.exe", "a\u200bb.zip"} {
		if _, err := releases.CleanAttachmentName(bad); !releases.IsUserError(err) && err == nil {
			t.Fatalf("%q debía rechazarse", bad)
		}
	}
}

func TestAttachmentMime(t *testing.T) {
	for name, want := range map[string]string{"a.zip": "application/zip", "a.tar.gz": "application/gzip", "a.bin": "application/octet-stream", "a.html": "application/octet-stream", "a.SVG": "application/octet-stream", "a.js": "application/octet-stream", "a.asc": "application/pgp-signature", "sin-extension": "application/octet-stream"} {
		if got := releases.AttachmentMime(name); got != want {
			t.Fatalf("%s: %s (quería %s)", name, got, want)
		}
	}
}

func TestAttachments(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	dir := t.TempDir()
	svc := releases.New(q, fakeJig{}, trunks.New(q, &markJig{}), nil, dir)
	who := trunks.Actor{Kind: "user", ID: &ana.ID, Name: "ana", ResponsibleID: &ana.ID}
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	rel, err := svc.Create(ctx, p, cp, who, 3, releases.Input{Tag: "v1.0", Tx: 3})
	if err != nil || !rel.Draft {
		t.Fatalf("borrador: %+v %v", rel, err)
	}

	payload := bytes.Repeat([]byte("binario\x00"), 1000)
	att, err := svc.AddAttachment(ctx, p, rel, who, "app-linux-amd64.zip", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	if att.SHA256 != hex.EncodeToString(sum[:]) || att.Size != int64(len(payload)) || att.Mime != "application/zip" || att.UploadedBy != "ana" {
		t.Fatalf("adjunto: %+v", att)
	}
	onDisk := filepath.Join(dir, "releases", p.ID.String(), rel.ID.String(), "adjuntos", att.ID.String())
	if side, err := os.ReadFile(onDisk + ".sha256"); err != nil || string(side) != att.SHA256+"  app-linux-amd64.zip\n" {
		t.Fatalf("el .sha256 al lado: %q %v", side, err)
	}
	if left, _ := filepath.Glob(onDisk + "*.part"); len(left) != 0 {
		t.Fatalf("quedó un temporal: %v", left)
	}

	// Un nombre repetido (sin importar mayúsculas) o el de un archivo generado se rechaza.
	if _, err := svc.AddAttachment(ctx, p, rel, who, "APP-linux-amd64.ZIP", bytes.NewReader(payload)); !releases.IsUserError(err) {
		t.Fatalf("repetido: %v", err)
	}
	if _, err := svc.AddAttachment(ctx, p, rel, who, releases.AssetName(p.Slug, "v1.0", "zip"), bytes.NewReader(payload)); !releases.IsUserError(err) {
		t.Fatalf("nombre de un archivo generado: %v", err)
	}
	if _, err := svc.AddAttachment(ctx, p, rel, who, "vacio.bin", bytes.NewReader(nil)); !releases.IsUserError(err) {
		t.Fatalf("vacío: %v", err)
	}

	// Descarga y contador.
	f, got, err := svc.OpenAttachment(ctx, rel, "App-Linux-Amd64.zip")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(f)
	f.Close()
	if !bytes.Equal(raw, payload) || got.ID != att.ID {
		t.Fatal("el contenido bajado no es el subido")
	}
	svc.CountDownload(ctx, rel.ID, att.Name)
	svc.CountDownload(ctx, rel.ID, att.Name)
	list, _ := svc.Attachments(ctx, rel.ID)
	if len(list) != 1 || list[0].Downloads != 2 {
		t.Fatalf("contador: %+v", list)
	}
	if _, _, err := svc.OpenAttachment(ctx, rel, "../x"); err == nil {
		t.Fatal("una ruta no es un nombre")
	}

	// Topes (chicos para la prueba): por archivo, por versión y por cantidad. Un rechazo no deja archivos ni filas.
	big := bytes.Repeat([]byte("x"), 100)
	if _, err := svc.AddAttachmentLimits(ctx, p, rel, who, "grande.bin", bytes.NewReader(big), 50, 1<<20, 10); !releases.IsUserError(err) || !strings.Contains(err.Error(), "por archivo") {
		t.Fatalf("tope por archivo: %v", err)
	}
	used := int64(len(payload))
	if _, err := svc.AddAttachmentLimits(ctx, p, rel, who, "otro.bin", bytes.NewReader(big), 1000, used+50, 10); !releases.IsUserError(err) || !strings.Contains(err.Error(), "no cabe") {
		t.Fatalf("tope por versión: %v", err)
	}
	if _, err := svc.AddAttachmentLimits(ctx, p, rel, who, "otro.bin", bytes.NewReader(big), 1000, 1<<20, 1); !releases.IsUserError(err) || !strings.Contains(err.Error(), "hasta 1 adjuntos") {
		t.Fatalf("tope de cantidad: %v", err)
	}
	if list, _ = svc.Attachments(ctx, rel.ID); len(list) != 1 {
		t.Fatalf("los rechazos dejaron filas: %+v", list)
	}
	entries, _ := os.ReadDir(filepath.Dir(onDisk))
	if len(entries) != 2 { // el adjunto y su .sha256
		t.Fatalf("los rechazos dejaron archivos: %v", entries)
	}

	// Reemplazar: uno que no cabe deja el viejo como estaba; uno que cabe lo cambia, aunque la versión ya esté en sus topes.
	if _, err := svc.ReplaceAttachmentLimits(ctx, p, rel, who, att.Name, bytes.NewReader(big), 1000, 50, 1); !releases.IsUserError(err) {
		t.Fatalf("reemplazo que no cabe: %v", err)
	}
	if _, err := os.Stat(onDisk); err != nil {
		t.Fatalf("un reemplazo rechazado se llevó el viejo: %v", err)
	}
	next, err := svc.ReplaceAttachmentLimits(ctx, p, rel, who, "APP-linux-amd64.zip", bytes.NewReader(big), 1000, used, 1)
	if err != nil {
		t.Fatalf("reemplazar: %v", err)
	}
	if list, _ = svc.Attachments(ctx, rel.ID); len(list) != 1 || list[0].ID != next.ID || list[0].Size != 100 || list[0].Downloads != 2 {
		t.Fatalf("queda uno, el nuevo: %+v", list)
	}
	if _, err := os.Stat(onDisk); !os.IsNotExist(err) {
		t.Fatalf("el archivo viejo sigue: %v", err)
	}
	att, onDisk = next, filepath.Join(filepath.Dir(onDisk), next.ID.String())

	// Borrar quita fila, archivos y contador; de un borrador borrado se va toda la carpeta.
	if err := svc.DeleteAttachment(ctx, p, who, rel, att.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(onDisk); !os.IsNotExist(err) {
		t.Fatalf("el archivo sigue: %v", err)
	}
	if n := svc.DownloadCounts(ctx, rel.ID)[att.Name]; n != 0 {
		t.Fatalf("el contador sigue: %d", n)
	}
	if err := svc.DeleteAttachment(ctx, p, who, rel, att.ID); err != releases.ErrNotFound {
		t.Fatalf("borrar dos veces: %v", err)
	}
	if _, err := svc.AddAttachment(ctx, p, rel, who, "otra.sig", bytes.NewReader(payload)); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteDraft(ctx, p, who, "v1.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "releases", p.ID.String(), rel.ID.String())); !os.IsNotExist(err) {
		t.Fatalf("la carpeta del borrador sigue: %v", err)
	}
}

// Subir o quitar un adjunto de una versión publicada y marcarla como «la última» avisan; volver a marcarla, no.
func TestAdjuntosYLaUltimaAvisan(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	svc := releases.New(q, fakeJig{}, trunks.New(q, &markJig{}), nil, t.TempDir())
	t.Cleanup(svc.Wait)
	var seen []string
	svc.OnEdit = func(_ context.Context, _ store.Project, rel releases.Release, by string, changed []string) {
		seen = append(seen, rel.Tag+" "+by+" "+strings.Join(changed, ","))
	}
	who := trunks.Actor{Kind: "user", ID: &ana.ID, Name: "ana", ResponsibleID: &ana.ID}
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	rel, err := svc.Create(ctx, p, cp, who, 3, releases.Input{Tag: "v1.0", Tx: 3, Publish: true})
	if err != nil {
		t.Fatal(err)
	}
	att, err := svc.AddAttachment(ctx, p, rel, who, "app.bin", strings.NewReader("binario"))
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteAttachment(ctx, p, who, rel, att.ID); err != nil {
		t.Fatal(err)
	}
	for _, on := range []bool{true, true, false, false} {
		if _, err := svc.SetLatest(ctx, p, who, "v1.0", on); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"v1.0 ana assets", "v1.0 ana assets", "v1.0 ana latest", "v1.0 ana latest"}
	if strings.Join(seen, "|") != strings.Join(want, "|") {
		t.Fatalf("avisos: %q", seen)
	}
}
