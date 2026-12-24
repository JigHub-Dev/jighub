package web

import (
	"errors"
	"fmt"
	"jighub/internal/proposals"
	"jighub/internal/reglaclaves"
	"jighub/internal/web/vistas/vcodigo"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSubirRutasQueNoSeSuben(t *testing.T) {
	for p, want := range map[string]string{
		"a.go": "", "src/gitignore": "", ".gitignore": "", "target.txt": "", "docs/jig.toml.md": "",
		".git/config": ".git/", "a/.GIT/x": ".GIT/", "a/.jig": ".jig", "jig.toml": "jig.toml", "sub/JIG.toml": "JIG.toml",
		".git./config": ".git./", "a/.GIT./x": ".GIT./", "git~1/config": "git~1/", "x/GIT~2": "GIT~2", "jig~1/x": "jig~1/", "jig.toml.": "jig.toml.",
		"JIG~1.TOM": "JIG~1.TOM", ".git::$INDEX_ALLOCATION/x": ".git::$INDEX_ALLOCATION/", "git~a/x": "", "digit~1.go": "",
		"web/node_modules/x/y.js": "node_modules/", "Target/debug/x": "Target/", "a/dist/b": "dist/", ".venv/bin/python": ".venv/", "a/.DS_Store": ".DS_Store",
	} {
		if got := uploadSkipped(p); got != want {
			t.Errorf("uploadSkipped(%q) = %q, se esperaba %q", p, got, want)
		}
	}
}

func TestSubirRutasInvalidas(t *testing.T) {
	for _, p := range []string{"", "/a", "../a", "a/../b", "a//b", `a\b`, "a\x00", "a\nb", "a\u202eb", "a\u200bb", "\ufeffa", " a", "a ", "d /x"} {
		if _, err := checkUploadPath(p); err == nil {
			t.Errorf("%q se admitió", p)
		}
	}
	for _, p := range []string{"a", "d/e.txt", "año/ñandú.md", "con espacio/x y.txt"} {
		if got, err := checkUploadPath(p); err != nil || got != p {
			t.Errorf("%q: %q %v", p, got, err)
		}
	}
}

func TestSubirSecretos(t *testing.T) {
	for _, p := range []string{".env", "a/.env.local", "id_rsa", "k/servidor.pem", "c.key", "credentials.json"} {
		if !reglaclaves.Today().AsksName(p) {
			t.Errorf("%q no se marcó", p)
		}
	}
	for _, p := range []string{"env.go", "README.md", "monkey.go", "keys.ts"} {
		if reglaclaves.Today().AsksName(p) {
			t.Errorf("%q se marcó", p)
		}
	}
	key := []byte("x\n-----BEGIN OPENSSH " + "PRIVATE KEY-----\n" + strings.Repeat("Ab1+", 16) + "\n")
	if line, _ := secretLine("id", key); line != 2 {
		t.Error("secretLine no ve la clave")
	}
	if line, _ := secretLine("a.go", []byte("package a\n")); line != 0 {
		t.Error("secretLine ve una clave donde no la hay")
	}
}

func TestSubirRutasQueChocan(t *testing.T) {
	bad := func(paths ...string) []string {
		var out []string
		for _, p := range uploadClashes(paths) {
			out = append(out, p.Path)
		}
		return out
	}
	if got := bad("a.go", "d/b.go", "d/c.go"); len(got) != 0 {
		t.Errorf("sin choques: %v", got)
	}
	for _, c := range [][]string{{"a", "a"}, {"a", "A"}, {"a", "a/b"}, {"D/x", "d/y"}, {"é.txt", "e\u0301.txt"}} {
		if got := bad(c...); len(got) == 0 {
			t.Errorf("%q: sin choque", c)
		}
	}
}

func TestSubirTopesDichos(t *testing.T) {
	if got := (vcodigo.UploadLimits{Files: 1000, Bytes: 3 << 20, FileBytes: 3 << 20}).Phrase(); got != "Hasta 1000 archivos y 3,0 MB en total." {
		t.Errorf("%q", got)
	}
	if got := (vcodigo.UploadLimits{Files: 5000, Bytes: 90 << 20, FileBytes: 10 << 20}).Phrase(); !strings.Contains(got, "cada archivo, hasta 10,0 MB") {
		t.Errorf("%q", got)
	}
}

// Ataque: rutas muy profundas. No se guarda una copia por cada carpeta de cada ruta (eran más de 1 GB con 5000 rutas de 5 MB).
func TestSubirRutasProfundasNoCrecenEnMemoria(t *testing.T) {
	deep := "A" + strings.Repeat("/A", 500)
	if got := uploadClashes([]string{deep}); len(got) != 1 || !strings.Contains(got[0].Why, "carpetas") {
		t.Fatalf("profundidad: %v", got)
	}
	many := make([]string, 5000)
	for i := range many {
		many[i] = fmt.Sprintf("A%04d", i) + strings.Repeat("/A", 500)
	}
	if got := uploadClashes(many); len(got) != 1 || !strings.Contains(got[0].Why, "juntas") {
		t.Fatalf("bytes juntos: %d", len(got))
	}
	// Una carpeta más que el máximo ya no entra.
	if got := uploadClashes([]string{"a" + strings.Repeat("/d", uploadDepthMax+1)}); len(got) != 1 || !strings.Contains(got[0].Why, "carpetas") {
		t.Fatalf("una carpeta de más: %v", got)
	}
	// Lo peor que sí se admite: 5000 rutas distintas con el máximo de carpetas, sin pasar del total.
	for i := range many {
		many[i] = fmt.Sprintf("Área%04d", i) + strings.Repeat("/dir-largo", uploadDepthMax-1) + "/x"
		if n := strings.Count(many[i], "/"); n != uploadDepthMax {
			t.Fatalf("%d carpetas", n)
		}
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got := uploadClashes(many)
	runtime.ReadMemStats(&after)
	if len(got) != 0 {
		t.Fatalf("admitidas: %v", got[0])
	}
	if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 120 {
		t.Errorf("reservó %d MiB", mb)
	}
}

// Ataque: una conexión que manda muy despacio para quedarse con un hueco.
func TestSubirCortaAQuienVaDespacio(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	now := t0
	var deadlines []time.Time
	p := &pacedReader{r: strings.NewReader(strings.Repeat("x", 1<<20)), start: t0, now: func() time.Time { return now },
		deadline: func(d time.Time) error { deadlines = append(deadlines, d); return nil }}
	b := make([]byte, 1024)
	if _, err := p.Read(b); err != nil {
		t.Fatal(err)
	}
	if d := deadlines[0]; d.After(t0.Add(uploadStall)) {
		t.Errorf("sin datos se espera %v", d.Sub(t0))
	}
	now = t0.Add(uploadGrace + time.Second) // 1 KiB en más de medio minuto
	if _, err := p.Read(b); !errors.Is(err, errUploadSlow) {
		t.Errorf("iba despacio y siguió: %v", err)
	}
	p.N, now = uploadMinRate*3600, t0.Add(uploadReadTime)
	if _, err := p.Read(b); !errors.Is(err, errUploadSlow) {
		t.Errorf("pasó del máximo: %v", err)
	}
}

// Ataque: restos de subidas cortadas. Se barren los viejos, no los que están en marcha.
func TestSubirBarreLosRestosViejos(t *testing.T) {
	root := t.TempDir()
	old, live := filepath.Join(root, "s-viejo"), filepath.Join(root, "s-nuevo")
	for _, d := range []string{old, live} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	then := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(old, then, then); err != nil {
		t.Fatal(err)
	}
	sweepUploads(root)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("quedó el viejo")
	}
	if _, err := os.Stat(live); err != nil {
		t.Error("borró el que está en marcha")
	}
}

// Ataque: cuentas lentas que ocupan los huecos. Las grandes tienen su turno: no dejan fuera a las pequeñas, y una cuenta tiene uno.
func TestSubirTurnosGrandeYPequeno(t *testing.T) {
	var e subidaEstado
	e.init()
	for i := range uploadSlots {
		if !e.take(e.busy, fmt.Sprint("lenta", i), true, uploadSlots) {
			t.Fatal("no dio hueco grande")
		}
	}
	if e.take(e.busy, "otra-grande", true, uploadSlots) {
		t.Error("pasó del tope de grandes")
	}
	if !e.take(e.busy, "pequena", false, uploadSmallSlots) {
		t.Error("las grandes dejaron fuera a una pequeña")
	}
	if e.take(e.busy, "pequena", false, uploadSmallSlots) {
		t.Error("dos huecos para la misma cuenta")
	}
	e.free(e.busy, "lenta0")
	if !e.take(e.busy, "otra-grande", true, uploadSlots) {
		t.Error("no se liberó el hueco")
	}
}

func TestProposalTooBigBeforeASlot(t *testing.T) {
	for _, c := range []struct {
		direct bool
		length int64
		want   bool
	}{
		{false, 100 << 20, true},
		{false, -1, true},
		{false, proposals.MaxTotal + 1<<20, false},
		{true, 100 << 20, false},
	} {
		if got := proposalTooBig(c.direct, c.length); got != c.want {
			t.Errorf("proposalTooBig(%v, %d) = %v", c.direct, c.length, got)
		}
	}
}
