package config_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/config"
)

// TestNombresConocidos falla si algo lee una variable JIGHUB_ que al arrancar se daría por mal escrita.
func TestNombresConocidos(t *testing.T) {
	servidor, ajenas := config.ListaDelServidor(), config.ListaAjenas()
	leidas := variablesDelCodigo(t)
	for _, v := range leidas {
		if !slices.Contains(servidor, v) {
			t.Errorf("el código lee %s: apúntala en delServidor (internal/config/conocidas.go)", v)
		}
	}
	for _, v := range servidor {
		if !slices.Contains(leidas, v) {
			t.Errorf("%s sobra en delServidor: el código ya no la lee", v)
		}
	}
	for v, donde := range variablesDeFuera(t) {
		if !slices.Contains(servidor, v) && !slices.Contains(ajenas, v) {
			t.Errorf("%s, de %s: apúntala en ajenas (internal/config/conocidas.go)", v, donde)
		}
	}
}

// variablesDeFuera son las que leen las pruebas, los clientes, los guiones y los compose, cada una con un archivo donde sale.
func variablesDeFuera(t *testing.T) map[string]string {
	t.Helper()
	const nombre = `JIGHUB_[A-Z0-9_]*[A-Z0-9]`
	entero := regexp.MustCompile(`^` + nombre + `$`)
	// En una prueba solo cuenta lo que se lee: también hay nombres inventados a propósito.
	enPrueba := regexp.MustCompile(`(?:Getenv|LookupEnv)\("(` + nombre + `)"\)|\b\w+\s*=\s*"(` + nombre + `)"\s*(?://[^\n]*)?\n`)
	enGuion := regexp.MustCompile(`(?:^|[^A-Za-z0-9_])(JIGHUB_[A-Z0-9_]*)`)
	// En un documento, solo lo que se usa como variable ($NOMBRE o ${NOMBRE}).
	enDocumento := regexp.MustCompile(`\$\{?(` + nombre + `)`)

	raiz := filepath.Join("..", "..")
	vistas := map[string]string{}
	err := filepath.WalkDir(raiz, func(ruta string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", "target", ".jig", "tmp", "dist", "third_party":
				return fs.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(raiz, ruta)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		arriba, _, _ := strings.Cut(rel, "/")
		var patron *regexp.Regexp
		switch {
		case strings.HasSuffix(rel, "_templ.go"):
			return nil
		case strings.HasSuffix(rel, "_test.go"):
			patron = enPrueba
		case strings.HasSuffix(rel, ".go"):
			f, err := parser.ParseFile(token.NewFileSet(), ruta, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if s, err := strconv.Unquote(lit.Value); err == nil && entero.MatchString(s) {
						vistas[s] = rel
					}
				}
				return true
			})
			return nil
		case strings.HasSuffix(rel, ".md"):
			patron = enDocumento
		case slices.Contains([]string{"deploy", "scripts", "sdk", "web", "motor", "docker-compose.yml", "Dockerfile", "Makefile", "jig.toml"}, arriba):
			patron = enGuion
		default:
			return nil
		}
		b, err := os.ReadFile(ruta)
		if err != nil {
			return err
		}
		for _, m := range patron.FindAllStringSubmatch(string(b), -1) {
			for _, v := range m[1:] {
				if entero.MatchString(v) {
					vistas[v] = rel
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return vistas
}

// Se sugiere el nombre bueno, no se avisa de lo que sí se lee y nunca sale un valor.
func TestDesconocidas(t *testing.T) {
	const clave = "c2VjcmV0by1xdWUtbm8tc2FsZQ"
	mal := func(resto string) string { return "JIGHUB_" + resto }
	entorno := []string{
		mal("SECRETKEY") + "=" + clave,
		mal("DATABSE_URL") + "=" + clave,
		mal("SMTP_PASSWORD") + "=" + clave,
		mal("NADA_QUE_VER") + "=1",
		mal("SECRET_KEY: ") + clave + "==",
		mal("SECRET_KEY") + "=" + clave,
		mal("VERSION") + "=1",
		mal("DB_SERVICE_HOST") + "=10.0.0.1",
		mal("DB_PORT") + "=tcp://10.0.0.1:5432",
		"OTRA=1",
	}
	want := []config.Desconocida{
		{Nombre: mal("DATABSE_URL"), Parecida: mal("DATABASE_URL")},
		{Nombre: mal("NADA_QUE_VER")},
		{Nombre: mal("SECRETKEY"), Parecida: mal("SECRET_KEY")},
		{Nombre: mal("SECRET_KEY…"), Parecida: mal("SECRET_KEY")},
		{Nombre: mal("SMTP_PASSWORD"), Parecida: mal("SMTP_PASS")},
	}
	if got := config.Desconocidas(entorno); !slices.Equal(got, want) {
		t.Errorf("salió %+v", got)
	}
}
