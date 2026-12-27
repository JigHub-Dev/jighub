package web_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// Los ejemplos de los SDK se sacan de sus propios archivos y se ejecutan contra jighub entero con un jigd de verdad. Solo se
// cambia la dirección de la instalación (y, en TypeScript, la ruta del import). Sin node, python3 o go, esa parte se salta.
// Además, ningún ejemplo puede mandar un parámetro que la ruta no declare: el servidor lo pasaría por alto sin avisar.
func TestEjemplosDeLosSDK(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	jd := jigdtest.Start(t)
	jd.Create("web", map[string]string{"README.md": "# web\n"})
	jd.Create("api", map[string]string{"README.md": "# api\n"})
	pool := dbtest.Pool(t)
	ctx := context.Background()
	ts := httptest.NewUnstartedServer(nil)
	url := "http://" + ts.Listener.Addr().String()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: url, OrgSlug: "acme", OrgName: "Acme", SyncAll: true, DataDir: t.TempDir()}
	jc := jigd.New(jd.Socket)
	srv, err := web.New(ctx, cfg, pool, jc)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	bus := live.NewBus()
	hub := notify.New(q, notify.AuthzDirectory{Q: q, A: authz.New(q)}, nil)
	srv.SetVivo(hub, bus, &live.Watcher{Q: q, JD: jc, Hub: hub, Bus: bus, OrgSlug: cfg.OrgSlug})
	declared := http.NewServeMux()
	params := map[string][]string{}
	var unknown sync.Map
	handler := srv.Handler()
	ts.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, route := declared.Handler(r); route != "" {
			for name := range r.URL.Query() {
				if !slices.Contains(params[route], name) {
					unknown.Store(route+" ?"+name, true)
				}
			}
		}
		handler.ServeHTTP(w, r)
	})
	ts.Start()
	t.Cleanup(ts.Close)

	org, err := q.GetOrgBySlug(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	az := authz.New(q)
	caller := accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"}
	bot, err := accounts.New(pool, az).CreateAgent(ctx, caller, accounts.AgentInput{Handle: "claude-ana"})
	if err != nil {
		t.Fatal(err)
	}
	// Un agente solo llega a los proyectos a los que se le da acceso.
	proj, err := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "web"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: proj.ID, UserID: &bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	tk := tokens.New(pool, az)
	token := func(owner store.User, perms ...authz.Action) string {
		raw, _, err := tk.Create(ctx, caller, tokens.CreateInput{Owner: owner, Name: "ejemplos", Permissions: perms})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	// land es para poner los issues en la cola; a los ejemplos les basta con lo demás.
	person := token(ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	agent := token(bot, authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose)

	// read devuelve los bloques ```lang de un archivo del repositorio.
	read := func(file, lang string) []string {
		data, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range regexp.MustCompile("(?s)```"+lang+"\n(.*?)```").FindAllStringSubmatch(string(data), -1) {
			out = append(out, m[1])
		}
		if len(out) == 0 {
			t.Fatalf("%s: sin bloques %s", file, lang)
		}
		return out
	}
	dir := t.TempDir()
	write := func(name, content string) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// run ejecuta un ejemplo: tiene que acabar bien, sin escribir errores y diciendo lo que se espera.
	run := func(t *testing.T, sub, tok string, env []string, want string, name string, args ...string) {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = filepath.Join(dir, sub)
		cmd.Env = append(append(os.Environ(), "JIGHUB_TOKEN="+tok, "PYTHONDONTWRITEBYTECODE=1", "NODE_NO_WARNINGS=1"), env...)
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s %v: %v\n%s%s", name, args, err, stdout.String(), stderr.String())
		}
		if stderr.Len() > 0 || !strings.Contains(stdout.String(), want) {
			t.Fatalf("%s %v: se esperaba %q\nsalida: %s\nerrores: %s", name, args, want, stdout.String(), stderr.String())
		}
	}
	send := func(t *testing.T, method, path, body string) map[string]any {
		t.Helper()
		req, err := http.NewRequest(method, url+"/api/v1/projects/acme/web"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+person)
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		if res.StatusCode >= 300 || (res.StatusCode != 204 && json.NewDecoder(res.Body).Decode(&out) != nil) {
			t.Fatalf("%s %s: %d", method, path, res.StatusCode)
		}
		return out
	}
	// El issue sale en los listados y es el que los agentes de ejemplo toman de la cola.
	queue := func(t *testing.T, title string) {
		t.Helper()
		issue := send(t, "POST", "/issues", `{"title":"`+title+`"}`)
		send(t, "PUT", fmt.Sprintf("/issues/%.0f/queue", issue["number"]), `{}`)
	}
	res, err := ts.Client().Get(url + "/api/v1/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]struct {
			Parameters []struct{ Name, In string }
		}
	}
	err = json.NewDecoder(res.Body).Decode(&spec)
	res.Body.Close()
	if err != nil || len(spec.Paths) == 0 {
		t.Fatalf("openapi.json: %v", err)
	}
	for path, operations := range spec.Paths {
		for method, operation := range operations {
			route := strings.ToUpper(method) + " " + path
			declared.Handle(route, http.NotFoundHandler())
			for _, p := range operation.Parameters {
				if p.In == "query" {
					params[route] = append(params[route], p.Name)
				}
			}
		}
	}
	queue(t, "Ejemplo")

	t.Run("typescript", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil || exec.Command(node, "-e", "process.exit(process.features.typescript ? 0 : 1)").Run() != nil {
			t.Skip("sin un node que ejecute TypeScript")
		}
		index := "file://" + filepath.Join(root, "sdk/typescript/src/index.ts")
		blocks := read("sdk/typescript/README.md", "ts")
		write("client.mts", strings.NewReplacer("./sdk/typescript/src/index.ts", index, "https://hub.example.com", url).Replace(blocks[0]))
		run(t, "", person, nil, "Ejemplo", node, "client.mts")
		write("hook.mts", `import { signWebhook, verifyWebhookRequest } from "`+index+`";
const secret = "secreto-de-prueba";
const sent = new TextEncoder().encode("{}");
const headers = { "Jighub-Signature": await signWebhook(secret, new Date(), sent) };
const request = new Request("http://receptor.test/", { method: "POST", body: sent, headers });
`+blocks[1]+"console.log(body.byteLength);\n")
		run(t, "", person, nil, "2", node, "hook.mts")
		write("agent.mts", `import { Client } from "`+index+`";
import { proposeNextIssue } from "file://`+filepath.Join(root, "sdk/typescript/test/agent-example.ts")+`";
const client = new Client("`+url+`", { token: process.env.JIGHUB_TOKEN });
const solve = async (_brief, read) => ({ "README.md": (await read("README.md")) + "TypeScript\n" });
console.log((await proposeNextIssue(client, "acme", "web", solve))?.url);
`)
		run(t, "", agent, nil, "/acme/web/propuesta", node, "agent.mts")
	})

	t.Run("python", func(t *testing.T) {
		python, err := exec.LookPath("python3")
		if err != nil {
			t.Skip("sin python3")
		}
		env := []string{"PYTHONPATH=" + filepath.Join(root, "sdk/python") + string(os.PathListSeparator) + filepath.Join(root, "sdk/python/tests")}
		blocks := read("sdk/python/README.md", "python")
		write("client.py", strings.ReplaceAll(blocks[0], "https://hub.example.com", url))
		run(t, "", person, env, "Ejemplo", python, "client.py")
		write("hook.py", `import io
import time

from jighub import webhooks

secret = "secreto-de-prueba"
sent = b"{}"


class self:
    headers = {"Jighub-Signature": webhooks.sign(secret, time.time(), sent), "Content-Length": "2"}
    rfile = io.BytesIO(sent)


`+blocks[1]+"print(len(body))\n")
		run(t, "", person, env, "2", python, "hook.py")
		queue(t, "Otro")
		write("agent.py", `import os

from agent_example import propose_next_issue
from jighub import Client

client = Client("`+url+`", os.environ["JIGHUB_TOKEN"])
solve = lambda brief, read: {"README.md": read("README.md") + "Python\n"}
print(propose_next_issue(client, "acme", "web", solve)["url"])
`)
		run(t, "", agent, env, "/acme/web/propuesta", python, "agent.py")
	})

	t.Run("go", func(t *testing.T) {
		goBin, err := exec.LookPath("go")
		if err != nil {
			t.Skip("sin go")
		}
		doc, err := os.ReadFile(filepath.Join(root, "sdk/go/jighub/doc.go"))
		if err != nil {
			t.Fatal(err)
		}
		var short []string
		for _, line := range strings.Split(string(doc), "\n") {
			if code, ok := strings.CutPrefix(line, "//\t"); ok {
				short = append(short, code)
			}
		}
		program := func(name, imports, body string) {
			write(name+"/go.mod", "module ejemplo\n\ngo 1.23\n\nrequire github.com/jighub-dev/jighub/sdk/go v0.0.0\n\nreplace github.com/jighub-dev/jighub/sdk/go => "+filepath.Join(root, "sdk/go")+"\n")
			write(name+"/main.go", "package main\n\nimport (\n"+imports+"\n\t\"github.com/jighub-dev/jighub/sdk/go/jighub\"\n)\n\nfunc main() {\n\tctx := context.Background()\n"+
				strings.ReplaceAll(body, "https://hub.example.com", url)+"}\n")
		}
		program("doc", "\t\"context\"\n\t\"fmt\"\n\t\"log\"\n\t\"os\"\n",
			strings.Join(short, "\n")+"\nif err != nil {\nlog.Fatal(err)\n}\nfmt.Println(\"cambios\", len(page.Data))\n")
		program("list", "\t\"context\"\n\t\"errors\"\n\t\"fmt\"\n\t\"log\"\n\t\"os\"\n", read("docs/API.md", "go")[0])
		// La firma de un webhook, tal como la enseña la referencia de /api/.
		reference, err := os.ReadFile("apidocs.go")
		if err != nil {
			t.Fatal(err)
		}
		sample := regexp.MustCompile("\"go\": `import (\"[^\"]+\")\n\n([^`]+)`").FindStringSubmatch(string(reference))
		if sample == nil {
			t.Fatal("apidocs.go: sin el ejemplo de Go")
		}
		write("hook/go.mod", "module ejemplo\n\ngo 1.23\n\nrequire github.com/jighub-dev/jighub/sdk/go v0.0.0\n\nreplace github.com/jighub-dev/jighub/sdk/go => "+filepath.Join(root, "sdk/go")+"\n")
		write("hook/main.go", "package main\n\nimport (\n\t\"fmt\"\n\t\"net/http\"\n\t\"time\"\n\t"+sample[1]+"\n)\n\nfunc main() {\n\tsecret, body := \"secreto-de-prueba\", []byte(\"{}\")\n\tr := &http.Request{Header: http.Header{}}\n\tr.Header.Set(\"Jighub-Signature\", webhooks.Sign(secret, time.Now(), body))\n\t"+sample[2]+"\n\tfmt.Println(\"firma\", err)\n}\n")
		env := []string{"GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off"}
		run(t, "doc", person, env, "cambios", goBin, "run", "-p", "3", ".")
		// El ejemplo filtra por agente y nadie ha entrado nada como «refactor»: basta con que acabe bien.
		run(t, "list", person, env, "", goBin, "run", "-p", "3", ".")
		run(t, "hook", person, env, "firma <nil>", goBin, "run", "-p", "3", ".")
	})

	unknown.Range(func(call, _ any) bool {
		t.Errorf("un ejemplo manda un parámetro que la ruta no tiene: %s", call)
		return true
	})
}
