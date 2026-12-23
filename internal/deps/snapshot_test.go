package deps

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/deps/lockfile"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// arbolFalso es un tronco con sus archivos.
type arbolFalso map[string]string

func (a arbolFalso) ReadFile(_ context.Context, _ string, _ uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	return []byte(a[path]), jigd.CatInfo{}, nil
}

func (a arbolFalso) Tree(_ context.Context, _ string, _ uint64, dir string) (jigd.Tree, error) {
	var out jigd.Tree
	seen := map[string]bool{}
	for path, data := range a {
		rest := path
		if dir != "" {
			var found bool
			if rest, found = strings.CutPrefix(path, dir+"/"); !found {
				continue
			}
		}
		name, _, isDir := strings.Cut(rest, "/")
		full := strings.TrimPrefix(dir+"/"+name, "/")
		if seen[full] {
			continue
		}
		seen[full] = true
		e := jigd.TreeEntry{Name: name, Path: full, Kind: "file", Size: int64(len(data))}
		if isDir {
			e.Kind, e.Size = "dir", 0
		}
		out.Entries = append(out.Entries, e)
	}
	return out, nil
}

// En un tronco aparte se recorre el árbol: se leen los archivos de dependencias, no los de carpetas instaladas, y lo que no
// se entiende queda dicho en el documento.
func TestSnapshotDeUnTronco(t *testing.T) {
	read := arbolFalso{
		"go.mod":                "module x\n\nrequire example.com/a v1.2.3\n",
		"web/package-lock.json": "{no es json",
		"node_modules/b/go.mod": "module b\n\nrequire example.com/no v1.0.0\n",
		"docs/leeme.md":         "nada",
	}
	s := &Service{}
	got, err := s.Snapshot(context.Background(), read, store.Project{Slug: "p"}, "v1", 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Files) != 2 || len(got.Packages) != 1 || got.Packages[0].Name != "example.com/a" || got.Partial {
		t.Fatalf("snapshot: %+v", got)
	}
	if note := got.Note(); !strings.Contains(note, "web/package-lock.json") {
		t.Errorf("nota: %q", note)
	}
	if _, err := s.Snapshot(context.Background(), read, store.Project{}, "v1", 0); !errors.Is(err, ErrNoChange) {
		t.Errorf("@0: %v", err)
	}
}

// El filtro previo de las rutas no deja fuera ningún archivo que se reconozca.
func TestPatronDeArchivosDeDependencias(t *testing.T) {
	re := regexp.MustCompile(lockfile.Pattern)
	for _, p := range []string{"package-lock.json", "npm-shrinkwrap.json", "a/pnpm-lock.yaml", "yarn.lock", "go.mod", "Cargo.lock",
		"poetry.lock", "uv.lock", "Pipfile.lock", "Gemfile.lock", "Gemfile", "pom.xml", "composer.lock", "composer.json",
		"packages.lock.json", "packages.App.lock.json", "gradle.lockfile", "buildscript-gradle.lockfile", "requirements-dev.txt",
		"build.gradle", "build.gradle.kts", "Directory.Packages.props", "Directory.Build.props", "packages.config",
		"gradle/libs.versions.toml", "x/App.csproj", "App.fsproj", "App.vbproj"} {
		if !lockfile.Recognizes(p) {
			t.Errorf("%s no se reconoce", p)
		}
		if !re.MatchString(p) {
			t.Errorf("%s no casa con el patrón", p)
		}
	}
}
