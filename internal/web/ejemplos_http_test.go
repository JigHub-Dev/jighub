package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/jobs"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// Los ejemplos con curl de la documentación, sacados de los propios archivos y ejecutados con bash contra jighub entero con un
// jigd de verdad. Solo cambian los nombres de muestra. Cada llamada tiene que responder 2xx, y un bloque con curl que no se
// ejecute aquí ni esté apartado con su motivo hace fallar la prueba.
func TestEjemplosHTTPDeLaDocumentacion(t *testing.T) {
	ej := nuevoEjemplos(t)

	for _, lang := range []string{"", "en/"} {
		help := "ayuda/" + lang
		ej.run(help+"api.md: quién soy", ej.block(help+"api.md", "/api/v1/user"), "JIGHUB_TOKEN="+ej.pat)

		ej.land("viejo.md", "se borra con el ejemplo\n", "ana")
		commit := strings.Replace(ej.block(help+"api.md", "/commits"), `"base_tx": 41`, `"base_tx": `+ej.tip(), 1)
		ej.run(help+"api.md: escribir archivos", commit, "JIGHUB_TOKEN="+ej.pat)

		n := ej.tip()
		analysis := strings.NewReplacer("changes/N/", "changes/"+n+"/")
		for _, mark := range []string{"analysis/sarif", "coverage.xml"} {
			// go y coverage generan los informes que aquí ya están escritos.
			ej.run(help+"analisis.md: "+mark, "go() { :; }\ncoverage() { :; }\n"+analysis.Replace(ej.block(help+"analisis.md", mark)),
				"JIGHUB_TOKEN="+ej.pat, "JIGHUB_URL="+origin)
		}

		// El bot: guarda su token en un archivo (se lo pega la persona), crea un issue y comenta en él.
		ej.stdin = ej.bot + "\n"
		ej.shell(help+"bots-cerodots.md: guardar el token", ej.block(help+"bots-cerodots.md", "umask 077"), 0)
		ej.stdin = ""
		ej.run(help+"bots-cerodots.md: crear issue", ej.block(help+"bots-cerodots.md", `/issues" \`))
		comment := strings.Replace(ej.block(help+"bots-cerodots.md", "/comments"), "/issues/12/", "/issues/"+ej.lastIssue()+"/", 1)
		ej.run(help+"bots-cerodots.md: comentar", comment)

		deploy := strings.Replace(ej.block(help+"despliegues.md", "desplegar.sh"), `"tx":128`, `"tx":`+ej.tip(), 1)
		ej.run(help+"despliegues.md: guion", deploy, "JIGHUB_DEPLOY_TOKEN="+ej.pat)

		// Paquetes desde CI: el canje y, con el token que deja, la subida del archivo.
		version := map[string]string{"": "1.0.0", "en/": "1.0.1"}[lang]
		upload := strings.NewReplacer("?tx=12", "?tx=1", "/1.0.0/", "/"+version+"/").Replace(ej.block(help+"paquetes.md", "--data-binary @app.tar.gz"))
		ej.run(help+"paquetes.md: canje y subida", ej.block(help+"paquetes.md", "oauth/token")+"\n"+upload, "OIDC="+ej.idp.token(t, origin))
		ej.run(help+"paquetes.md: subida con token propio", strings.Replace(upload, "/"+version+"/", "/2."+version+"/", 1), "JIGHUB_TOKEN="+ej.pat)
	}

	// docs/API.md
	ej.run("API.md: exportar e importar issues", ej.block("docs/API.md", "/issue-exports"), "JIGHUB_TOKEN="+ej.pat)
	ej.eventually("la importación termina", func() bool {
		_, got := ej.e.api(t, "/api/v1/projects/equipo/proyecto-nuevo/issues?state=all", ej.pat)
		list, _ := got["data"].([]any)
		return len(list) > 0
	})

	approve := strings.Replace(ej.block("docs/API.md", "/approve"), "/A3/", "/"+ej.pendingApproval()+"/", 1)
	ej.run("API.md: aprobar", approve, "TOKEN="+ej.pat)

	n := ej.tip()
	ej.run("API.md: análisis", ej.block("docs/API.md", "analysis/sarif"), "JIGHUB_TOKEN="+ej.pat, "JIGHUB_URL="+origin, "ORG=equipo", "PROYECTO=web", "N="+n)
	ej.run("API.md: comprobaciones", ej.block("docs/API.md", "changes/$TX/checks", "-d '{"), "JIGHUB_TOKEN="+ej.pat, "TX="+n)

	// El mismo aviso en GitHub Actions: los pasos `run`, con las expresiones de Actions ya sustituidas.
	var steps []string
	for _, m := range regexp.MustCompile(`run: \|\n((?:          .*\n?)+)`).FindAllStringSubmatch(ej.block("docs/API.md", "actions/build")+"\n", -1) {
		steps = append(steps, strings.ReplaceAll("\n"+m[1], "\n          ", "\n"))
	}
	if len(steps) != 2 {
		t.Fatalf("el ejemplo de GitHub Actions tiene %d pasos con run", len(steps))
	}
	actions := strings.NewReplacer("${{ secrets.JIGHUB_TOKEN }}", ej.pat, "${{ job.status }}", "success").Replace(strings.Join(steps, "\n"))
	ej.run("API.md: GitHub Actions", actions, "TX="+n, "API="+origin+"/api/v1/projects/equipo/web/changes",
		"GITHUB_SERVER_URL=https://github.example", "GITHUB_REPOSITORY=acme/app", "GITHUB_RUN_ID=1")

	// Los ejemplos que escriben las pantallas y la API.
	sample := regexp.MustCompile(`class="ref-bloque">(curl [^<]*)<`).FindStringSubmatch(expect(t, ej.e.get(t, "/api/"), 200))
	if sample == nil {
		t.Fatal("/api/ ya no trae el ejemplo de curl")
	}
	ej.run("/api/", ej.names.Replace(html.UnescapeString(sample[1])), "JIGHUB_TOKEN="+ej.pat)

	sample = regexp.MustCompile(`(curl -sS -X POST [^<"]*)[<"]`).FindStringSubmatch(expect(t, ej.e.get(t, "/equipo/web/contribuir"), 200))
	if sample == nil {
		t.Fatal("la pantalla de contribuir ya no trae el ejemplo de curl")
	}
	ej.run("contribuir", html.UnescapeString(sample[1]), "JIGHUB_TOKEN="+ej.pat)

	code, setup := ej.e.api(t, "/api/v1/projects/equipo/web/packages/setup", ej.pat)
	if code != http.StatusOK {
		t.Fatalf("packages/setup: %d %v", code, setup)
	}
	fill := strings.NewReplacer("@ARCHIVO", "@app.tar.gz", "@FILE", "@app.tar.gz", "-o ARCHIVO", "-o bajado.bin", "-o FILE", "-o bajado.bin",
		"/ARCHIVO'", "/app.tar.gz'", "/FILE'", "/app.tar.gz'", "NOMBRE", "paquete", "NAME", "paquete", "VERSION", "3.0.0")
	text := func(key string) string { s, _ := setup[key].(string); return fill.Replace(s) }
	ej.run("packages/setup: publicar y bajar", text("generic_publish")+"\n"+text("generic_download"), "JIGHUB_TOKEN="+ej.pat)
	if got, _ := os.ReadFile(filepath.Join(ej.home, "bajado.bin")); string(got) != packageBytes {
		t.Errorf("packages/setup: lo bajado no es lo publicado (%d bytes)", len(got))
	}
	ci := strings.ReplaceAll(text("generic_publish"), "3.0.0", "3.0.1")
	ej.run("packages/setup: CI", text("ci_command")+"\n"+ci, "OIDC="+ej.idp.token(t, origin))

	ej.allCovered()
}

// Los ejemplos de TypeScript y Python de /api/ son los de los README de cada SDK, que TestEjemplosDeLosSDK ejecuta.
func TestLosSDKDeLaReferenciaSonLosDeSusREADME(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	page := expect(t, e.get(t, "/api/"), 200, `href="#sdk-typescript"`, `href="#sdk-python"`)
	for _, sdk := range []struct{ dir, lang, start string }{
		{"typescript", "ts", "import { Client, JighubError }"},
		{"python", "python", "import os"},
	} {
		readme, err := os.ReadFile(filepath.Join("..", "..", "sdk", sdk.dir, "README.md"))
		if err != nil {
			t.Fatal(err)
		}
		_, block, ok := strings.Cut(string(readme), "```"+sdk.lang+"\n")
		block, _, closed := strings.Cut(block, "\n```")
		if !ok || !closed {
			t.Fatalf("sdk/%s/README.md: sin ejemplo", sdk.dir)
		}
		sample := regexp.MustCompile(`class="ref-bloque">(` + regexp.QuoteMeta(sdk.start) + `[^<]*)<`).FindStringSubmatch(page)
		if sample == nil {
			t.Fatalf("/api/ no trae el ejemplo de %s", sdk.dir)
		}
		if got, want := html.UnescapeString(sample[1]), strings.ReplaceAll(block, "https://hub.example.com", origin); got != want {
			t.Errorf("%s: /api/ y el README ya no dicen lo mismo\n--- /api/\n%s\n--- README\n%s", sdk.dir, got, want)
		}
	}
}

const packageBytes = "un paquete de mentira\n"

type ejemplos struct {
	t      *testing.T
	e      *env
	jd     *jigdtest.Server
	idp    *ciIdP
	pat    string
	bot    string
	home   string
	stdin  string
	names  *strings.Replacer
	seen   map[string]bool // bloques ejecutados: archivo + texto tal como está escrito
	landed int
}

func nuevoEjemplos(t *testing.T) *ejemplos {
	t.Helper()
	for _, bin := range []string{"bash", "curl", "jq", "gzip"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("falta %s para ejecutar los ejemplos", bin)
		}
	}
	ctx := context.Background()
	jd := jigdtest.Start(t)
	jd.Create("web", map[string]string{
		"README.md":          "# web\n",
		"go.mod":             "module ejemplo\n\ngo 1.21\n",
		"internal/calc/c.go": "package calc\n\n// Uno devuelve 1.\nfunc Uno() int {\n\treturn 1\n}\n",
		"scripts/resumen.py": "print(1)\n",
		"modulo-a/App.java":  "class App {}\n",
		"jig.toml":           "[[approval.zones]]\nname = \"pagos\"\npaths = [\"pagos/**\"]\n",
		"datos/config.json":  "{}\n",
		"docs/guide.md":      "# Guía\n",
	})
	// El destino de la importación: un proyecto sin issues ni propuestas.
	jd.Create("proyecto-nuevo", map[string]string{"README.md": "# nuevo\n"})
	idp := newCIIdP(t)
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: origin, OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true,
		DataDir: t.TempDir(), SSOAllowPrivate: true}
	srv, err := web.New(ctx, cfg, pool, jigd.New(jd.Socket))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	sessions, err := auth.New(pool, q, cfg.BaseURL, false)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{srv: srv, h: srv.Handler(), service: sessions, q: q, pl: pool}
	e.login(t)

	// La cola de exportar e importar, sin arrancar: un bucle corre lo pendiente.
	exports, loads := srv.IssueExports(), srv.IssueLoads()
	rc, err := jobs.New(pool, q, nil, jobs.WithIssueExports(exports), jobs.WithIssueLoads(loads))
	if err != nil {
		t.Fatal(err)
	}
	srv.SetJobs(rc)
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			case <-time.After(200 * time.Millisecond):
			}
			for query, run := range map[string]func(context.Context, uuid.UUID) error{
				"SELECT id FROM issue_exports WHERE state = 'queued'":                        exports.Run,
				"SELECT id FROM issue_file_imports WHERE state IN ('uploaded', 'confirmed')": loads.Run,
			} {
				var id uuid.UUID
				if pool.QueryRow(ctx, query+" LIMIT 1").Scan(&id) == nil {
					if err := run(ctx, id); err != nil {
						t.Log("cola de issues:", err)
					}
				}
			}
		}
	}()
	t.Cleanup(func() { close(stop); <-stopped })

	ana, err := q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, ana.ID)
	caller := accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"}
	org := mustOrg(t, e)
	proj, err := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "web"})
	if err != nil {
		t.Fatal(err)
	}
	acc, tk := accounts.New(pool, authz.New(q)), tokens.New(pool, authz.New(q))
	agent := func(handle string) store.User {
		u, err := acc.CreateAgent(ctx, caller, accounts.AgentInput{Handle: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: proj.ID, UserID: &u.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	token := func(owner store.User, perms ...authz.Action) string {
		raw, _, err := tk.Create(ctx, caller, tokens.CreateInput{Owner: owner, Name: "ejemplos-" + owner.Handle, Permissions: perms})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	ej := &ejemplos{t: t, e: e, jd: jd, idp: idp, home: t.TempDir(), seen: map[string]bool{}}
	ej.bot = token(agent("mi-bot"), authz.ProjectRead, authz.ProjectComment)
	ej.pat = token(ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectPropose, authz.ProjectChecks, authz.ProjectSettings, authz.ProjectApprove,
		authz.ProjectComment, authz.ProjectDeploy, authz.PackageRead, authz.PackagePublish, authz.IssuesExport, authz.IssuesImport, authz.UserRead,
		authz.OrgRead)

	// El entorno del guion de despliegue y la política de CI de los paquetes.
	expect(t, e.cpost(t, "/equipo/web/ajustes/entornos", url.Values{"nombre": {"produccion"}}), 303)
	agent("ci-bot")
	expect(t, e.cpost(t, "/equipo/web/ajustes/ci", url.Values{"nombre": {"Publicar desde main"}, "emisor": {"custom"}, "emisor_url": {idp.srv.URL},
		"audiencia": {origin}, "sub": {"repo:acme/app:ref:refs/heads/main"}, "agente": {"ci-bot"}, "permiso": {"package.publish"}, "segundos": {"300"}}), 303)

	// Los informes y archivos que los ejemplos suben.
	files := map[string]string{
		"app.tar.gz":       packageBytes,
		"desplegar.sh":     "#!/bin/sh\nexit 0\n",
		"cover.out":        "mode: set\nejemplo/internal/calc/c.go:4.16,6.2 1 1\n",
		"resultados.sarif": `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"demo"}},"results":[{"ruleId":"R1","level":"warning","message":{"text":"x"},"locations":[{"physicalLocation":{"artifactLocation":{"uri":"internal/calc/c.go"},"region":{"startLine":4}}}]}]}]}`,
		"coverage.xml":     `<?xml version="1.0"?><coverage><packages><package name="."><classes><class name="resumen.py" filename="scripts/resumen.py"><lines><line number="1" hits="1"/></lines></class></classes></package></packages></coverage>`,
		"jacoco.xml":       `<?xml version="1.0" encoding="UTF-8"?><report name="a"><package name=""><sourcefile name="App.java"><line nr="1" mi="0" ci="1" mb="0" cb="0"/></sourcefile></package></report>`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(ej.home, name), []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ej.names = strings.NewReplacer(
		"https://TU-JIGHUB", origin, "https://YOUR-JIGHUB", origin, "https://tu-jighub", origin, "https://your-jighub", origin,
		"https://jighub.example.com", origin, "https://jighub.ejemplo.com", origin,
		"mi-org/proyecto-nuevo", "equipo/proyecto-nuevo",
		"mi-organizacion/mi-proyecto", "equipo/web", "my-org/my-project", "equipo/web", "mi-org/mi-proyecto", "equipo/web",
		"acme/web", "equipo/web", "ORG/PROYECTO", "equipo/web", "organizacion/proyecto", "equipo/web", "org/project", "equipo/web",
		"jighub_org=organizacion", "jighub_org=equipo", "jighub_project=mi-proyecto", "jighub_project=web", "jighub_project=my-project", "jighub_project=web",
	)

	ts := httptest.NewServer(e.h)
	t.Cleanup(ts.Close)
	// curl lleva localhost:8080 al servidor de pruebas por su archivo de configuración y apunta cada respuesta en la salida de
	// errores, sin tocar los ejemplos ni lo que capturan.
	rc2 := "connect-to = \"localhost:8080:" + strings.TrimPrefix(ts.URL, "http://") + "\"\nnoproxy = \"*\"\n" +
		"write-out = \"%{stderr}\\n<<%{http_code} %{method} %{url_effective}>>\\n\"\n"
	if err := os.WriteFile(filepath.Join(ej.home, ".curlrc"), []byte(rc2), 0o600); err != nil {
		t.Fatal(err)
	}
	return ej
}

// blocks son los bloques de código de un documento. «ayuda/…» es la ayuda de la web; lo demás cuelga de la raíz.
func (ej *ejemplos) blocks(file string) []string {
	ej.t.Helper()
	path := filepath.FromSlash(file)
	if !strings.HasPrefix(file, "ayuda/") {
		path = filepath.Join("..", "..", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		ej.t.Fatal(err)
	}
	var out []string
	var block []string
	in := false
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			if in {
				out = append(out, strings.Join(block, "\n"))
			}
			in, block = !in, nil
			continue
		}
		if in {
			block = append(block, line)
		}
	}
	return out
}

// block es el primer bloque del documento que trae todas las marcas, con los nombres de muestra cambiados.
func (ej *ejemplos) block(file string, marks ...string) string {
	ej.t.Helper()
next:
	for _, b := range ej.blocks(file) {
		for _, m := range marks {
			if !strings.Contains(b, m) {
				continue next
			}
		}
		ej.seen[file+"\x00"+b] = true
		return ej.names.Replace(b)
	}
	ej.t.Fatalf("%s ya no trae un bloque con %q", file, marks)
	return ""
}

// shell ejecuta un ejemplo y comprueba que hizo al menos min llamadas, todas con respuesta 2xx.
func (ej *ejemplos) shell(name, script string, min int, vars ...string) {
	ej.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "--noprofile", "--norc", "-e", "-c", script)
	cmd.Dir = ej.home
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + ej.home, "CURL_HOME=" + ej.home}, vars...)
	cmd.Stdin = strings.NewReader(ej.stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	calls := regexp.MustCompile(`<<(\d{3}) (\S+) (\S+)>>`).FindAllStringSubmatch(stderr.String(), -1)
	failed := err != nil || len(calls) < min
	for _, c := range calls {
		failed = failed || c[1][0] != '2'
	}
	if failed {
		ej.t.Errorf("%s: %v\n--- guion\n%s\n--- salida\n%s\n--- errores\n%s", name, err, script, stdout.String(), stderr.String())
		return
	}
	ej.t.Logf("%s: %d llamadas", name, len(calls))
}

func (ej *ejemplos) run(name, script string, vars ...string) {
	ej.t.Helper()
	ej.shell(name, script, 1, vars...)
}

func (ej *ejemplos) tip() string {
	ej.t.Helper()
	code, got := ej.e.api(ej.t, "/api/v1/projects/equipo/web/trunk", ej.pat)
	n, ok := got["tip"].(float64)
	if code != http.StatusOK || !ok {
		ej.t.Fatalf("tronco: %d %v", code, got)
	}
	return strconv.Itoa(int(n))
}

func (ej *ejemplos) lastIssue() string {
	ej.t.Helper()
	_, got := ej.e.api(ej.t, "/api/v1/projects/equipo/web/issues", ej.pat)
	list, _ := got["data"].([]any)
	top := 0.0
	for _, v := range list {
		if n, _ := v.(map[string]any)["number"].(float64); n > top {
			top = n
		}
	}
	return strconv.Itoa(int(top))
}

func (ej *ejemplos) land(path, content, agent string) json.RawMessage {
	ej.t.Helper()
	ej.landed++
	motive := "cambio de prueba " + strconv.Itoa(ej.landed)
	return ej.jd.Call("land", map[string]any{"project": "web", "files": []map[string]any{{"path": path, "content": content}},
		"motive": motive, "task": motive, "agent": agent})
}

// pendingApproval deja un cambio retenido en la zona protegida y devuelve su identificador.
func (ej *ejemplos) pendingApproval() string {
	ej.t.Helper()
	ej.land("pagos/a.txt", "1\n", "agente-pagos")
	var id string
	ej.eventually("hay una aprobación pendiente", func() bool {
		_, got := ej.e.api(ej.t, "/api/v1/projects/equipo/web/approvals", ej.pat)
		if list, _ := got["data"].([]any); len(list) > 0 {
			id, _ = list[0].(map[string]any)["id"].(string)
		}
		return id != ""
	})
	return id
}

func (ej *ejemplos) eventually(what string, ok func() bool) {
	ej.t.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			ej.t.Fatalf("no llegó a pasar: %s", what)
		}
	}
}

// allCovered falla si un documento trae un bloque con curl que no se ejecutó y no está apartado.
func (ej *ejemplos) allCovered() {
	ej.t.Helper()
	// Lo que no se ejecuta aquí, por qué.
	skip := []string{
		"install.sh",           // baja un instalador de fuera y lo ejecuta
		"deploy/instalar.sh",   // instala el servidor
		"/v1/auth-info",        // la contesta jigd a través del proxy de la instalación
		"Pásala a curl así",    // instrucciones para un bot, no una orden
		"Pass it to curl like", // lo mismo, en inglés
	}
	files := []string{"README.md", "docs/API.md", "docs/DESPLIEGUE.md"}
	for _, pattern := range []string{"ayuda/*.md", "ayuda/en/*.md"} {
		more, err := filepath.Glob(pattern)
		if err != nil || len(more) == 0 {
			ej.t.Fatalf("%s: %v", pattern, err)
		}
		for _, f := range more {
			files = append(files, filepath.ToSlash(f))
		}
	}
	for _, file := range files {
	next:
		for _, b := range ej.blocks(file) {
			if !regexp.MustCompile(`(^|[^\w/-])curl\s+[-"'h$]`).MatchString(b) || ej.seen[file+"\x00"+b] {
				continue
			}
			for _, s := range skip {
				if strings.Contains(b, s) {
					continue next
				}
			}
			ej.t.Errorf("%s: un bloque con curl que esta prueba no ejecuta:\n%s", file, b)
		}
	}
}
