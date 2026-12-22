package onboarding_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/jigdtest"
	"jighub/internal/onboarding"
)

// Los nombres de módulo, crate y paquete salen siempre válidos, aunque el nombre del proyecto sea raro.
func TestTemplateIdentifiers(t *testing.T) {
	cases := []struct{ slug, goMod, crate, node, pyDist, pyPkg string }{
		{"demo", "demo", "demo", "demo", "demo", "demo"},
		{"mi-proyecto", "mi-proyecto", "mi_proyecto", "mi-proyecto", "mi-proyecto", "mi_proyecto"},
		{"web.api_v2", "web.api_v2", "web_api_v2", "web.api_v2", "web.api_v2", "web_api_v2"},
		{"2fa", "2fa", "p_2fa", "2fa", "2fa", "p_2fa"},
		{"_privado", "privado", "privado", "privado", "privado", "privado"},
		{"fin.", "fin", "fin", "fin", "fin", "fin"},
		{"test", "test", "test_app", "test", "test", "test_app"},
		{"std", "std-app", "std_app", "std", "std", "std"},
		{"json", "json", "json", "json", "json", "json_app"},
		{"fn", "fn", "fn_app", "fn", "fn", "fn"},
		{"class", "class", "class", "class", "class", "class_app"},
		{"___", "app", "app", "app", "app", "app"},
		{"Ñandú", "and", "and", "and", "and", "and_app"},
	}
	for _, c := range cases {
		got := []string{onboarding.GoModule(c.slug), onboarding.CrateName(c.slug), onboarding.NodePackage(c.slug), onboarding.PyDist(c.slug), onboarding.PyPackage(c.slug)}
		want := []string{c.goMod, c.crate, c.node, c.pyDist, c.pyPkg}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%q: identificador %d = %q, se esperaba %q", c.slug, i, got[i], want[i])
			}
		}
	}
	reCrate := regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	for _, s := range []string{"a", "9", "_x", "x-y.z", "ÁÉÍ", "a--b", "-"} {
		if c := onboarding.CrateName(s); !reCrate.MatchString(c) {
			t.Errorf("crate inválido para %q: %q", s, c)
		}
		if p := onboarding.PyPackage(s); !regexp.MustCompile(`^[a-z][a-z0-9_]*$`).MatchString(p) {
			t.Errorf("paquete inválido para %q: %q", s, p)
		}
	}
}

func TestTemplatesShape(t *testing.T) {
	if len(onboarding.Templates) != 5 || onboarding.Templates[0].ID != onboarding.TemplateEmpty {
		t.Fatalf("plantillas: %+v", onboarding.Templates)
	}
	if _, ok := onboarding.ParseTemplate(""); !ok {
		t.Error("vacío es la plantilla por omisión")
	}
	if _, ok := onboarding.ParseTemplate("cobol"); ok {
		t.Error("una plantilla desconocida no existe")
	}
	n := onboarding.Names{Slug: "mi-app", Jigd: "mi-app", Title: "Mi app"}
	for _, tpl := range onboarding.Templates {
		code := tpl.Code(n)
		if tpl.ID == onboarding.TemplateEmpty {
			if len(code) != 0 || len(tpl.Preview()) != 0 {
				t.Errorf("la plantilla vacía no lleva código: %v", code)
			}
			if !strings.Contains(tpl.JigToml(), "# check =") {
				t.Errorf("la plantilla vacía deja los comandos comentados")
			}
			continue
		}
		if len(code) < 3 || len(tpl.Preview()) != len(code) {
			t.Errorf("%s: código %v", tpl.ID, code)
		}
		tm := tpl.JigToml()
		check, test, ok := tpl.Commands()
		for _, want := range []string{"check = " + strconv.Quote(check), "test = " + strconv.Quote(test), "command = " + strconv.Quote(test), "[verify]", "[agent_kit]"} {
			if !ok || !strings.Contains(tm, want) {
				t.Errorf("%s: jig.toml sin %q:\n%s", tpl.ID, want, tm)
			}
		}
		in := onboarding.Initial{Readme: true, Gitignore: true, JigToml: true, License: "mit", Holder: "Acme", Year: 2026, Template: tpl.ID}
		files := in.Files(n, "Una app")
		for _, f := range []string{"README.md", ".gitignore", "jig.toml", "LICENSE"} {
			if _, ok := files[f]; !ok {
				t.Errorf("%s: falta %s", tpl.ID, f)
			}
		}
		if rd := files["README.md"]; !strings.Contains(rd, "# Mi app") || !strings.Contains(rd, "jig start") || !strings.Contains(rd, "--project mi-app") || !strings.Contains(rd, "```sh") || !strings.Contains(rd, "## Desarrollo") {
			t.Errorf("%s: README:\n%s", tpl.ID, rd)
		}
		for path, body := range files {
			if strings.Contains(body, "Mi app") && path != "README.md" {
				t.Errorf("%s: el título para mostrar no debe entrar al código (%s)", tpl.ID, path)
			}
		}
	}
	// Los nombres derivados llegan al código.
	if m := onboarding.Templates[1].Code(n)["go.mod"]; !strings.HasPrefix(m, "module mi-app\n") {
		t.Errorf("go.mod: %q", m)
	}
	if c := onboarding.Templates[2].Code(n)["Cargo.toml"]; !strings.Contains(c, `name = "mi_app"`) {
		t.Errorf("Cargo.toml: %q", c)
	}
	if c := onboarding.Templates[3].Code(n)["package.json"]; !strings.Contains(c, `"name": "mi-app"`) || !strings.Contains(c, `"type": "module"`) {
		t.Errorf("package.json: %q", c)
	}
	py := onboarding.Templates[4].Code(n)
	if _, ok := py["mi_app/__init__.py"]; !ok || !strings.Contains(py["pyproject.toml"], `packages = ["mi_app"]`) || !strings.Contains(py["tests/test_nucleo.py"], "from mi_app import saludo") {
		t.Errorf("paquete de Python: %v", py)
	}
}

var reCheck = regexp.MustCompile(`(?m)^(check|test) = ("(?:[^"\\]|\\.)*")$`)

// descargar deja bajo dir los archivos de la carpeta `path` del proyecto, tal como están en la punta.
func descargar(t *testing.T, jd *jigdEnv, project, path, dir string) {
	t.Helper()
	ctx := context.Background()
	tree, err := jd.client.Tree(ctx, project, 0, path)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range tree.Entries {
		if entry.Kind == "dir" {
			descargar(t, jd, project, entry.Path, dir)
			continue
		}
		b, _, err := jd.client.ReadFile(ctx, project, 0, entry.Path, 0)
		if err != nil {
			t.Fatal(err)
		}
		jigdtest.Write(t, dir, map[string]string{entry.Path: string(b)})
	}
}

// Cada plantilla se crea en un jigd real y los comandos check y test de su propio jig.toml PASAN de verdad sobre los archivos del
// proyecto. Si la herramienta del lenguaje (go, cargo, node, python3) no está en la máquina, ese caso se salta.
func TestTemplatesPassTheirCheck(t *testing.T) {
	e := newEnv(t)
	for _, tpl := range onboarding.Templates {
		if tpl.ID == onboarding.TemplateEmpty {
			continue
		}
		t.Run(tpl.ID, func(t *testing.T) {
			if _, err := exec.LookPath(tpl.Tool); err != nil {
				t.Skipf("sin %s en esta máquina", tpl.Tool)
			}
			if tpl.ID == "node" {
				if _, err := exec.LookPath("npm"); err != nil {
					t.Skip("sin npm en esta máquina")
				}
			}
			name := "pasa-" + tpl.ID
			if _, err := e.svc.Create(e.ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: name, Visibility: authz.VisPrivate,
				Initial: onboarding.Initial{Readme: true, Gitignore: true, JigToml: true, Template: tpl.ID}}); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			descargar(t, e.jd, name, "", dir)
			toml, err := os.ReadFile(filepath.Join(dir, "jig.toml"))
			if err != nil {
				t.Fatalf("jig.toml no está en @1: %v", err)
			}
			cmds := map[string]string{}
			for _, m := range reCheck.FindAllStringSubmatch(string(toml), -1) {
				c, err := strconv.Unquote(m[2])
				if err != nil {
					t.Fatalf("comando %s: %v", m[1], err)
				}
				cmds[m[1]] = c
			}
			if cmds["check"] == "" || cmds["test"] == "" {
				t.Fatalf("jig.toml sin check o test:\n%s", toml)
			}
			run := func(label, command string) {
				cmd := exec.Command("sh", "-c", command)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOFLAGS=-p=3", "CARGO_BUILD_JOBS=3", "CARGO_TERM_COLOR=never", "PYTHONDONTWRITEBYTECODE=1", "CI=1")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Errorf("%s (%s) falla: %v\n%s", label, command, err, out)
				}
			}
			run("check", cmds["check"])
			run("test", cmds["test"])
			if tpl.ID == "rust" {
				// El Cargo.lock de la plantilla es el que cargo habría escrito: con --locked no hay nada que actualizar.
				run("cargo --locked", "cargo check --locked --all-targets")
			}
		})
	}
}

func TestUnknownTemplateRejected(t *testing.T) {
	e := newEnv(t)
	_, err := e.svc.Create(e.ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "raro", Visibility: authz.VisPrivate, Initial: onboarding.Initial{Template: "cobol"}})
	if accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("plantilla desconocida: %v", err)
	}
}
