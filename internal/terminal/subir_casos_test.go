package terminal

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// gitDePrueba es un repositorio vacío en una carpeta temporal y la orden para trabajar en él.
func gitDePrueba(t *testing.T) (string, func(...string) string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("sin git")
	}
	dir := filepath.Join(t.TempDir(), "tienda")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.precomposeunicode=false", "-c", "core.ignorecase=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=Ana", "GIT_AUTHOR_EMAIL=ana@example.com", "GIT_COMMITTER_NAME=Ana", "GIT_COMMITTER_EMAIL=ana@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	return dir, git
}

// anota confirma un archivo escribiéndolo solo en el índice: así el disco de la prueba no decide qué nombres caben.
func anota(t *testing.T, dir string, git func(...string) string, modo, ruta, texto string) {
	t.Helper()
	cmd := exec.Command("git", "-C", dir, "hash-object", "-w", "--stdin")
	cmd.Stdin = strings.NewReader(texto)
	blob, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	git("update-index", "--add", "--cacheinfo", modo+","+strings.TrimSpace(string(blob))+","+ruta)
}

func TestAbrirRepoDiceQueHacer(t *testing.T) {
	ctx := context.Background()
	dir, git := gitDePrueba(t)
	quiere := func(carpeta, rama string, trozos ...string) {
		t.Helper()
		_, err := abrirRepo(ctx, carpeta, rama)
		if err == nil {
			t.Fatalf("%s: debía fallar", carpeta)
		}
		for _, trozo := range trozos {
			if !strings.Contains(err.Error(), trozo) {
				t.Errorf("falta %q en %v", trozo, err)
			}
		}
	}
	quiere(filepath.Join(dir, "no"), "", "no es una carpeta")
	quiere(t.TempDir(), "", "no es un repositorio", "jh subir")
	quiere(dir, "", "está vacío", "commit -m")

	git("commit", "-q", "--allow-empty", "-m", "uno")
	quiere(dir, "otra", "no existe", "main")
	dentro := filepath.Join(dir, "src")
	if err := os.Mkdir(dentro, 0o700); err != nil {
		t.Fatal(err)
	}
	quiere(dentro, "", "dentro del repositorio", "jh subir ")
	git("checkout", "-q", "--detach")
	quiere(dir, "", "HEAD está suelto", "--rama main", "switch -c")
	if r, err := abrirRepo(ctx, dir, "main"); err != nil || r.rama != "main" {
		t.Fatalf("con --rama vale: %v %+v", err, r)
	}

	// Desde otra copia de trabajo, el nombre es el del repositorio y la rama la de la copia.
	git("checkout", "-q", "main")
	copia := filepath.Join(t.TempDir(), "tienda-arreglo")
	git("worktree", "add", "-q", "-b", "arreglo", copia)
	r, err := abrirRepo(ctx, copia, "")
	if err != nil || r.rama != "arreglo" || r.principal != "main" || nombreDeRepo(r) != "tienda" {
		t.Fatalf("copia de trabajo: %v %+v %s", err, r, nombreDeRepo(r))
	}
}

func TestNombresQueChocanOJigNoAdmite(t *testing.T) {
	ctx := context.Background()
	dir, git := gitDePrueba(t)
	nfc, nfd := "caf\u00e9.txt", "cafe\u0301.txt"
	anota(t, dir, git, "100644", nfc, "uno\n")
	anota(t, dir, git, "100644", nfd, "dos\n")
	anota(t, dir, git, "100644", "Docs/a.md", "a\n")
	anota(t, dir, git, "100644", "docs/b.md", "b\n")
	anota(t, dir, git, "100644", "x/.jig/y", "y\n")
	git("commit", "-qm", "uno")
	r, err := abrirRepo(ctx, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	impide, _, err := revisarTopes(ctx, r, topesSubida{}, "")
	if err != nil {
		t.Fatal(err)
	}
	todo := strings.Join(impide, "\n")
	for _, quiero := range []string{"Nombres que chocan", "NFC y NFD", "mayúsculas", `caf\xc3\xa9.txt`, `cafe\xcc\x81.txt`, "Docs", "docs",
		"jig reserva el nombre .jig", "checkout --orphan limpia", "--rama limpia"} {
		if !strings.Contains(todo, quiero) {
			t.Errorf("falta %q en %s", quiero, todo)
		}
	}
	// Lo que se dice funciona: la rama nueva ya no tiene nada de eso y la de antes no se tocó.
	antes := git("rev-parse", "main")
	var guion []string
	for _, l := range strings.Split(impide[0], "\n") {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "git ") {
			guion = append(guion, l)
		}
	}
	cmd := exec.Command("bash", "-ec", strings.Join(guion, "\n"))
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Ana", "GIT_AUTHOR_EMAIL=ana@example.com", "GIT_COMMITTER_NAME=Ana", "GIT_COMMITTER_EMAIL=ana@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s\n%s", err, out, strings.Join(guion, "\n"))
	}
	if git("rev-parse", "main") != antes {
		t.Error("tocó main")
	}
	limpia, err := abrirRepo(ctx, dir, "limpia")
	if err != nil {
		t.Fatal(err)
	}
	h, err := recorrerHistoria(ctx, limpia, topesSubida{}, limpia.sha, "")
	if err != nil || len(h.nombres.choques) != 0 || len(h.nombres.malas.orden) != 0 || h.archivos != 4 {
		t.Fatalf("%v %+v %d", err, h.nombres.choques, h.archivos)
	}
}

func TestCambiarLasMayusculasEnUnaConfirmacionNoChoca(t *testing.T) {
	var n nombresDelRepo
	n.pon("Docs/a.md", "1")
	n.quita("Docs/a.md")
	n.pon("docs/a.md", "2")
	if len(n.choques) != 0 {
		t.Fatal(n.choques)
	}
	if claveDeNombre("stra\u00dfe") != claveDeNombre("STRASSE") || claveDeNombre("\u0131") != claveDeNombre("i") {
		t.Error("la clave no es la de jig")
	}
	for ruta, quiero := range map[string]bool{"a/.GIT/x": true, ".jig/env": true, "git~1": true, ".github/x": false, ".gitignore": false, "a\xff": true} {
		if (noAdmitida(ruta) != "") != quiero {
			t.Errorf("%q", ruta)
		}
	}
}

func TestAvisosDeLoQueNoSeSube(t *testing.T) {
	ctx := context.Background()
	dir, git := gitDePrueba(t)
	anota(t, dir, git, "100644", ".gitattributes", "*.psd filter=lfs diff=lfs merge=lfs -text\n")
	anota(t, dir, git, "100644", "logo.psd", "version https://git-lfs.github.com/spec/v1\noid sha256:"+strings.Repeat("a", 64)+"\nsize 12345\n")
	git("commit", "-qm", "uno")
	git("update-index", "--add", "--cacheinfo", "160000,"+git("rev-parse", "HEAD")+",lib/otra")
	git("commit", "-qm", "submódulo")
	git("tag", "v1")
	git("branch", "idea")
	git("checkout", "-q", "idea")
	git("commit", "-q", "--allow-empty", "-m", "a medias")
	git("checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(dir, "nuevo.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := abrirRepo(ctx, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := mirarArbol(ctx, r)
	if err != nil || !slices.Equal(a.submodulos, []string{"lib/otra"}) || !slices.Equal(a.lfs, []string{"logo.psd"}) || a.archivos != 2 {
		t.Fatalf("%v %+v", err, a)
	}
	todo := strings.Join(avisosDelRepo(ctx, r, a, 0), "\n")
	for _, quiero := range []string{"ramas con trabajo propio: idea", "etiquetas", "no está confirmado", "Submódulos (1)", "submodule update --init",
		"Git LFS (1)", "lfs install --local", "lfs untrack '*.psd'", "add --renormalize"} {
		if !strings.Contains(todo, quiero) {
			t.Errorf("falta %q en %s", quiero, todo)
		}
	}
}

func TestSubirPideDecirLaRamaSiNoEsLaPrincipal(t *testing.T) {
	dir, git := gitDePrueba(t)
	git("commit", "-q", "--allow-empty", "-m", "uno")
	git("switch", "-q", "-c", "idea")
	code, _, errs, pedidos, _ := subirCon(t, `{"jig_remote":"https://jig.example.com","personal_org":"ana"}`, "subir", dir)
	if code != salidaChoque || !strings.Contains(errs, "la principal es main") || !strings.Contains(errs, "--rama idea") {
		t.Fatalf("%d %s", code, errs)
	}
	if slices.ContainsFunc(pedidos, func(p string) bool { return strings.HasPrefix(p, "POST") }) {
		t.Errorf("no debía crear: %v", pedidos)
	}
}

func TestSubirPideDecirLaRamaSiNoHayPrincipal(t *testing.T) {
	dir, git := gitDePrueba(t)
	git("symbolic-ref", "HEAD", "refs/heads/develop")
	git("commit", "-q", "--allow-empty", "-m", "uno")
	git("switch", "-q", "-c", "idea")
	code, _, errs, pedidos, _ := subirCon(t, `{"jig_remote":"https://jig.example.com","personal_org":"ana"}`, "subir", dir)
	if code != salidaChoque || !strings.Contains(errs, "develop, idea") || !strings.Contains(errs, "--rama idea") {
		t.Fatalf("%d %s", code, errs)
	}
	if slices.ContainsFunc(pedidos, func(p string) bool { return strings.HasPrefix(p, "POST") }) {
		t.Errorf("no debía crear: %v", pedidos)
	}
}

func TestLasOrdenesQueSeProponenGuardanElDestino(t *testing.T) {
	ctx := context.Background()
	dir, git := gitDePrueba(t)
	if _, err := abrirRepo(ctx, dir, "", " --dueno acme"); err == nil || !strings.HasSuffix(err.Error(), " --dueno acme") {
		t.Fatal(err)
	}
	anota(t, dir, git, "100644", "a.md", "a\n")
	anota(t, dir, git, "100644", "A.md", "b\n")
	git("commit", "-qm", "uno")
	git("commit", "-q", "--allow-empty", "-m", "dos")
	r, err := abrirRepo(ctx, dir, "", " --dueno acme --nombre web")
	if err != nil {
		t.Fatal(err)
	}
	impide, _, err := revisarTopes(ctx, r, topesSubida{}, "")
	if err != nil || !strings.Contains(strings.Join(impide, "\n"), "--rama limpia --dueno acme --nombre web") {
		t.Fatalf("%v %v", err, impide)
	}

	// Un clon superficial se dice ya al mirar, con las órdenes enteras.
	somero := filepath.Join(t.TempDir(), "somero")
	git("clone", "-q", "--depth", "1", "file://"+dir, somero)
	code, out, errs, _, _ := subirCon(t, `{"jig_remote":"https://jig.example.com"}`, "subir", somero, "--dueno", "ana", "--nombre", "web", "--estado")
	for _, quiero := range []string{"clon superficial", "fetch --unshallow", "--dueno ana --nombre web"} {
		if code != salidaRechazo || !strings.Contains(errs, quiero) {
			t.Errorf("falta %q: %d %s %s", quiero, code, out, errs)
		}
	}
}

// Los enlaces que salen del proyecto se nombran todos antes de subir, aunque ya no estén en la punta, sin impedirlo.
func TestSubirDiceAntesLosEnlacesQueSalen(t *testing.T) {
	for ruta, casos := range map[string]map[string]bool{
		"a":          {"b": false, "../x": true, "/etc/hosts": true, "d/../..": true},
		"d/a":        {"../b": false, "../../x": true},
		".gitignore": {"otro": true},
	} {
		for destino, quiero := range casos {
			if noAdmiteEnlace(ruta, destino) != quiero {
				t.Errorf("%s → %s: quería %v", ruta, destino, quiero)
			}
		}
	}
	repo := repoDeEjemplo(t)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=Ana", "-c", "user.email=ana@example.com"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	for nombre, destino := range map[string]string{"viejo": "/etc/hosts", "fuera": "../otra", "dentro": "a.txt"} {
		if err := os.Symlink(destino, filepath.Join(repo, nombre)); err != nil {
			t.Skip("sin enlaces simbólicos")
		}
	}
	git("add", "-A")
	git("commit", "-qm", "enlaces")
	git("rm", "-q", "viejo")
	git("commit", "-qm", "sin el viejo")
	code, out, errs, _, jig := subirCon(t, `{"jig_remote":"https://jig.example.com","personal_org":"ana","leaves_out":true}`, "subir", repo)
	if code != 0 || !strings.Contains(out, "viejo → /etc/hosts") || !strings.Contains(out, "fuera → ../otra") || strings.Contains(out, "dentro →") {
		t.Fatalf("salió %d: %s%s", code, out, errs)
	}
	contiene(t, out, "--path viejo", "--path fuera")
	if !slices.ContainsFunc(jig, func(a string) bool { return strings.Contains(a, "upload") }) {
		t.Errorf("debía subir: %v", jig)
	}
}

// El puntero que pasa del tope no entra en la receta: sobre un proyecto con historia, uno solo rechazaría la subida.
func TestAvisoDeLFSDejaFueraDeLaRecetaLoQueNoCabe(t *testing.T) {
	ctx := context.Background()
	dir, git := gitDePrueba(t)
	puntero := func(peso string) string {
		return "version https://git-lfs.github.com/spec/v1\noid sha256:" + strings.Repeat("a", 64) + "\nsize " + peso + "\n"
	}
	anota(t, dir, git, "100644", ".gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n")
	anota(t, dir, git, "100644", "chico.bin", puntero("1000"))
	anota(t, dir, git, "100644", "enorme.bin", puntero("30000000"))
	git("commit", "-qm", "uno")
	r, err := abrirRepo(ctx, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := mirarArbol(ctx, r)
	if err != nil || !slices.Equal(a.lfsPesos, []int64{1000, 30000000}) {
		t.Fatalf("%v %+v", err, a)
	}
	dicho := avisoDeLFS(ctx, r, a, 10<<20)
	for _, quiero := range []string{"No caben", "enorme.bin (29 MiB)", "lfs track --filename enorme.bin", "lfs untrack '*.bin'"} {
		if !strings.Contains(dicho, quiero) {
			t.Errorf("falta %q en %s", quiero, dicho)
		}
	}
	a.lfs, a.lfsPesos = a.lfs[1:], a.lfsPesos[1:]
	if dicho := avisoDeLFS(ctx, r, a, 10<<20); strings.Contains(dicho, "lfs pull") {
		t.Errorf("si no cabe ninguno no hay receta: %s", dicho)
	}
}
