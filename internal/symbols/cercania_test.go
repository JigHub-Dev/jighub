package symbols

import (
	"slices"
	"testing"
)

// Lo importado por un alias del tsconfig cuenta como lo relativo; el punto de `usuario.service` es parte del nombre.
func TestRankAliasImports(t *testing.T) {
	tree := arbolDePrueba(map[string]string{"web/tsconfig.json": `{"compilerOptions": {"paths": {"@/*": ["./src/*"]}}}`})
	for _, c := range []struct{ src, want string }{
		{"import { New } from '@/comp/boton'\n", "web/src/comp/boton.ts"},
		{"import { New } from '@/usuario.service'\n", "web/src/usuario.service.ts"},
		{"import { New } from './usuario.service'\n", "web/src/usuario.service.ts"},
		{"import New from '@/comp'\n", "web/src/comp/index.ts"},
	} {
		defs := []Def{{Path: "web/a.ts", Lang: TypeScript, Name: "New"}, {Path: c.want, Lang: TypeScript, Name: "New"}}
		from := "web/src/app.ts"
		imports := append(fromImports(from, []byte(c.src)), aliasImports(from, []byte(c.src), tree.Stat, tree.Read)...)
		rankImports(defs, from, imports)
		if defs[0].Path != c.want {
			t.Errorf("%q: primero %s, quería %s", c.src, defs[0].Path, c.want)
		}
	}
}

func TestRankImports(t *testing.T) {
	for _, c := range []struct {
		from, src string
		defs      []Def
		want      []string
	}{
		{"cmd/a/main.go", "package main\n\nimport \"mod/internal/b\"\n",
			[]Def{{Path: "internal/a/x.go", Lang: Go, Name: "New"}, {Path: "internal/b/x.go", Lang: Go, Name: "New"}, {Path: "cmd/a/y.go", Lang: Go, Name: "New"}},
			[]string{"cmd/a/y.go", "internal/b/x.go", "internal/a/x.go"}},
		{"web/app.ts", "import { New } from './lib/dos'\nimport x from './lib'\n",
			[]Def{{Path: "web/uno.ts", Lang: TypeScript, Name: "New"}, {Path: "web/lib/index.ts", Lang: TypeScript, Name: "New"}, {Path: "web/lib/dos.ts", Lang: TypeScript, Name: "New"}},
			[]string{"web/lib/dos.ts", "web/uno.ts", "web/lib/index.ts"}},
		{"pkg/a/m.py", "from ..b.cosa import New\n",
			[]Def{{Path: "pkg/a/otra.py", Lang: Python, Name: "New"}, {Path: "pkg/b/cosa.py", Lang: Python, Name: "New"}},
			[]string{"pkg/b/cosa.py", "pkg/a/otra.py"}},
		{"src/main/java/a/M.java", "import com.acme.New;\n",
			[]Def{{Path: "src/main/java/a/Otra.java", Lang: Java, Name: "New"}, {Path: "src/main/java/com/acme/New.java", Lang: Java, Name: "New"}},
			[]string{"src/main/java/com/acme/New.java", "src/main/java/a/Otra.java"}},
	} {
		defs := slices.Clone(c.defs)
		Rank(defs, c.from)
		rankImports(defs, c.from, fromImports(c.from, []byte(c.src)))
		var got []string
		for _, d := range defs {
			got = append(got, d.Path)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, quería %v", c.from, got, c.want)
		}
	}
}
