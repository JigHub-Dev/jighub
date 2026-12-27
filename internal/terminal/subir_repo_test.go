package terminal

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// repoDeEjemplo es un repositorio con un archivo grande y un .env que ya se borraron: siguen en la historia.
func repoDeEjemplo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("sin git")
	}
	dir := filepath.Join(t.TempDir(), "Tienda")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ana", "-c", "user.email=ana@example.com"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	escribe := func(nombre, texto string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, nombre), []byte(texto), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	escribe("a.txt", "uno\n")
	escribe("datos grandes.bin", strings.Repeat("x", 4096))
	escribe(".env", "X=1\n")
	git("add", "-A", "-f")
	git("commit", "-qm", "uno")
	git("rm", "-q", "datos grandes.bin", ".env")
	git("commit", "-qm", "dos")
	return dir
}

func subirCon(t *testing.T, topes string, args ...string) (code int, out, errs string, pedidos, jig []string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pedidos = append(pedidos, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+string(b)))
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/user/upload":
			_, _ = io.WriteString(w, topes)
		case "/api/v1/orgs/ana/projects/empty":
			if strings.Contains(topes, `"no_crea"`) { // la sesión de «jh» sin la casilla de crear
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"Tu token no tiene project.create.","details":{"reason":"token_permission"}}}`)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"project":{"org":"ana","slug":"Tienda","jig_project":"tienda","visibility":"private"},"upload_command":"x"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe."}}`)
		}
	}))
	defer srv.Close()
	var salida, errores bytes.Buffer
	dir := conSesion(t, srv.URL)
	code = Ejecutar(context.Background(), Entorno{Args: args, Entrada: strings.NewReader(""), Salida: &salida, Errores: &errores,
		Var: func(k string) string {
			if k == variableConfig {
				return dir
			}
			return ""
		},
		Jig: func(_ context.Context, _ string, a ...string) ([]byte, error) {
			jig = append(jig, strings.Join(a, " "))
			if slices.Contains(a, "upload") {
				if strings.Contains(topes, `"deja_fuera"`) {
					return []byte(`{"ok":true,"result":{"commits":2,"tx":3,"excluded_count":1,"excluded":[{"path":"datos grandes.bin","why":"demasiado grande","size":9}]}}`), nil
				}
				return []byte(`{"ok":true,"result":{"commits":2,"tx":3}}`), nil
			}
			return []byte(`{"ok":true,"result":[]}`), nil
		}})
	return code, salida.String(), errores.String(), pedidos, jig
}

func TestSubirNoCreaNadaSiNoCabe(t *testing.T) {
	repo := repoDeEjemplo(t)
	const topes = `{"jig_remote":"https://jig.example.com","personal_org":"ana","max_file_bytes":1024,"max_files":2,"max_commits":1}`
	code, _, errs, pedidos, jig := subirCon(t, topes, "subir", repo)
	if code != salidaRechazo {
		t.Fatalf("%d %s", code, errs)
	}
	for _, quiero := range []string{"2 confirmaciones", "3 archivos", "datos grandes.bin", ".env", "no se creó"} {
		if !strings.Contains(errs, quiero) {
			t.Errorf("falta %q en %s", quiero, errs)
		}
	}
	if slices.ContainsFunc(pedidos, func(p string) bool { return strings.HasPrefix(p, "POST") }) || slices.ContainsFunc(jig, func(a string) bool { return strings.Contains(a, "upload") }) {
		t.Errorf("no debía crear ni subir: %v %v", pedidos, jig)
	}
}

func TestSubirCreaPrivadoYSube(t *testing.T) {
	repo := repoDeEjemplo(t)
	// Con un jig que deja fuera lo que no entra, el archivo grande y el .env solo se avisan.
	const topes = `{"jig_remote":"https://jig.example.com","personal_org":"ana","max_upload_bytes":1048576,"max_file_bytes":1024,"leaves_out":true}`
	code, out, errs, pedidos, jig := subirCon(t, topes, "subir", repo)
	if code != 0 {
		t.Fatalf("%d %s", code, errs)
	}
	if !slices.Contains(pedidos, `POST /api/v1/orgs/ana/projects/empty {"slug":"Tienda","visibility":"private"}`) {
		t.Errorf("pidió %v", pedidos)
	}
	if len(jig) != 2 || !strings.HasPrefix(jig[1], "--server https://jig.example.com git upload ") || !strings.HasSuffix(jig[1], " --project tienda --json") {
		t.Errorf("jig: %v", jig)
	}
	if !strings.Contains(out, "Aviso: Archivos de claves en la historia: .env") || !strings.Contains(out, "Pueden entrar en el proyecto") || !strings.Contains(out, "cámbiala") || !strings.Contains(out, "@3") {
		t.Errorf("salida: %s", out)
	}
}

// En un proyecto nuevo el total de la historia no tiene tope, y «--estado» dice lo que sí impide subir.
func TestSubirNuevoSinTopeDelTotal(t *testing.T) {
	repo := repoDeEjemplo(t)
	const topes = `{"jig_remote":"https://jig.example.com","personal_org":"ana","max_upload_bytes":10,"max_file_bytes":1024,"leaves_out":true}`
	if code, out, errs, _, _ := subirCon(t, topes, "subir", repo); code != 0 {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	const estrecho = `{"jig_remote":"https://jig.example.com","personal_org":"ana","max_files":2,"max_file_bytes":1024,"leaves_out":true}`
	code, out, errs, pedidos, _ := subirCon(t, estrecho, "subir", repo, "--estado")
	if code != 0 {
		t.Fatalf("%d %s", code, errs)
	}
	contiene(t, out, "No cabe", "3 archivos", "datos grandes.bin")
	if strings.Contains(out, "mandaría") || slices.ContainsFunc(pedidos, func(p string) bool { return strings.HasPrefix(p, "POST") }) {
		t.Errorf("el ensayo: %s %v", out, pedidos)
	}
}

func TestNombresQueJigNoDejaEntrar(t *testing.T) {
	for ruta, quiero := range map[string]bool{".env": true, "a/.ENV.local": true, ".env.example": false, "k/x.pem": true, "env.go": false} {
		if nombreBloqueado(ruta) != quiero {
			t.Errorf("%s", ruta)
		}
	}
}

// Recién subido, se dice cómo seguir: la carpeta para trabajar, el equipo y el agente.
func TestSubirDiceComoSeguir(t *testing.T) {
	repo := repoDeEjemplo(t)
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".env\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const topes = `{"jig_remote":"https://jig.example.com","personal_org":"ana","max_upload_bytes":1048576,"max_file_bytes":1024,"leaves_out":true}`
	code, out, errs, _, _ := subirCon(t, topes, "subir", repo)
	if code != 0 {
		t.Fatalf("%d %s", code, errs)
	}
	for _, quiero := range []string{"jig clone https://jig.example.com/tienda", `--project tienda start "describe la tarea"`, "jh enlace crear ana/", "jh agente conectar"} {
		if !strings.Contains(out, quiero) {
			t.Errorf("falta %q en %s", quiero, out)
		}
	}
}

// Quien sube un repositorio clonado de otro sitio se entera de cómo traer sus issues.
func TestSubirDiceComoTraerLosIssues(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "Tienda")
	repoCon(t, repo, "https://usuario:clave-secreta@github.com/acme/web.git")
	const topes = `{"jig_remote":"https://jig.example.com","personal_org":"ana","max_upload_bytes":1048576,"max_file_bytes":1024,"leaves_out":true}`
	code, out, errs, _, _ := subirCon(t, topes, "subir", repo)
	if code != 0 {
		t.Fatalf("%d %s", code, errs)
	}
	for _, quiero := range []string{"jh migrar ana/Tienda github acme/web", "/migrar/github?proyecto=ana/Tienda"} {
		if !strings.Contains(out, quiero) {
			t.Errorf("falta %q en %s", quiero, out)
		}
	}
	if strings.Contains(out, "clave-secreta") {
		t.Errorf("la clave de la dirección no se enseña: %s", out)
	}
}

// Sin la casilla de crear, el «no» dice cuáles marcar y con qué orden.
func TestSubirSinPermisoDeCrearDiceQueMarcar(t *testing.T) {
	repo := repoDeEjemplo(t)
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".env\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const topes = `{"jig_remote":"https://jig.example.com","personal_org":"ana","max_upload_bytes":1048576,"max_file_bytes":1024,"leaves_out":true,"no_crea":true}`
	code, _, errs, _, _ := subirCon(t, topes, "subir", repo)
	if code != salidaPermiso {
		t.Fatalf("%d %s", code, errs)
	}
	for _, quiero := range []string{"Crear proyectos nuevos vacíos", "Todos los que puedes ver", "jh entrar http", "--dueno"} {
		if !strings.Contains(errs, quiero) {
			t.Errorf("falta %q en %s", quiero, errs)
		}
	}
}

func TestLineasDeLoQueQuedoFuera(t *testing.T) {
	if l := lineasFuera(0, nil); l != nil {
		t.Errorf("sin nada fuera: %v", l)
	}
	fuera := []archivoFuera{{Path: "a.bin", Why: "es un ejecutable", Size: 9, Commit: "0123456789abcdef"}, {Path: "b", Why: "pesa\x1b[2J demasiado"}}
	for range 30 {
		fuera = append(fuera, archivoFuera{Path: "c", Why: "x"})
	}
	fuera = append(fuera, archivoFuera{Path: ".env", Why: "secreto", Commit: "fedcba9876543210", Exposed: true})
	l := lineasFuera(1200, fuera)
	todo := strings.Join(l, "\n")
	for _, quiero := range []string{"Quedaron fuera 1200 archivos:", "a.bin: es un ejecutable (9 bytes, confirmación 0123456789ab)", "y 1167 más",
		"esa clave ya estuvo en git, cámbiala: .env (primera confirmación fedcba987654)"} {
		if !strings.Contains(todo, quiero) {
			t.Errorf("falta %q en %s", quiero, todo)
		}
	}
	if len(l) != len(fuera)+3 || strings.ContainsRune(todo, '\x1b') || strings.Count(todo, "cámbiala") != 1 {
		t.Errorf("%d líneas: %q", len(l), todo)
	}
}

func TestEnlaceEnLaHistoria(t *testing.T) {
	if got := enlaceEnLaHistoria("/repo", "fuera", nil); !strings.Contains(got, "filter-repo") || !strings.Contains(got, "fuera") {
		t.Errorf("sin la orden para quitarlo: %q", got)
	}
	// Con la lista entera, una sola orden los quita todos.
	aviso := avisoDeEnlaces(repoLocal{raiz: "/repo"}, []enlaceQueSale{{ruta: "a", destino: "/x"}, {ruta: "b", destino: "/y"}})
	got := enlaceEnLaHistoria("/repo", "a", []string{"otro", aviso})
	if !strings.Contains(got, "\n  git -C /repo filter-repo --force --invert-paths --path a --path b\n") || strings.Count(got, "filter-repo --force") != 1 {
		t.Errorf("orden: %q", got)
	}
}

// El «no» de jig a una carpeta guardada con ceros a la izquierda sale con la forma de arreglarlo sin tocar la copia.
func TestRecetaParaCarpetasConCeros(t *testing.T) {
	if !esModoConCeros("la confirmación b435f64510a0 no entró: client-libraries: modo Git 040000 no soportado") || esModoConCeros("x: modo Git 100664 no soportado") {
		t.Fatal("reconoce mal el error de jig")
	}
	dicho := recetaSinCeros(repoLocal{raiz: "/r/redis", rama: "unstable"}, proyectoSubido{Org: "ana", Slug: "redis"})
	for _, quiero := range []string{"git init --bare -b unstable /r/redis-arreglado.git", "fast-export --all", "jh subir /r/redis-arreglado.git --rama unstable --dueno ana --nombre redis"} {
		if !strings.Contains(dicho, quiero) {
			t.Errorf("falta %q en %s", quiero, dicho)
		}
	}
}

// Lo que la subida deja fuera se manda también al servidor, para la pantalla de la migración; que no lo quiera no es un fallo.
func TestSubirMandaLoQueQuedoFuera(t *testing.T) {
	repo := repoDeEjemplo(t)
	const topes = `{"jig_remote":"https://jig.example.com","personal_org":"ana","max_upload_bytes":1048576,"max_file_bytes":1024,"leaves_out":true,"deja_fuera":true}`
	for _, args := range [][]string{{"subir", repo}, {"subir", repo, "--json"}} {
		code, out, errs, pedidos, _ := subirCon(t, topes, args...)
		want := `POST /api/v1/projects/ana/Tienda/upload-excluded {"excluded":[{"path":"datos grandes.bin","why":"demasiado grande"}],"excluded_count":1}`
		if code != salidaBien || !slices.Contains(pedidos, want) || !strings.Contains(out, "datos grandes.bin") {
			t.Errorf("%v: %d %s %s %v", args, code, out, errs, pedidos)
		}
	}
}
