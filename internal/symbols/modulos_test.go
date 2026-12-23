package symbols

import (
	"strings"
	"testing"
)

func arbolDePrueba(files map[string]string) Tree {
	return Tree{
		Stat: func(p string) string {
			if _, ok := files[p]; ok {
				return StatFile
			}
			for f := range files {
				if strings.HasPrefix(f, p+"/") {
					return StatDir
				}
			}
			return ""
		},
		Read: func(p string) []byte { return []byte(files[p]) },
	}
}

func TestResolveImports(t *testing.T) {
	files := map[string]string{
		"go.mod": "module ejemplo.dev/app\n\ngo 1.24\n", "internal/url/u.go": "", "internal/a/a.go": "",
		"web/lib/dos.ts": "", "web/lib/index.ts": "", "web/uno.ts": "",
		"pkg/b/cosa.py": "", "pkg/b/__init__.py": "",
		"src/main/java/com/acme/New.java": "", "c/util.h": "", "include/api.h": "", "src/red/mod.rs": "", "lib/cosa.rb": "",
	}
	for _, c := range []struct {
		from, src string
		want      []string // nombre=destino
	}{
		{"cmd/x/main.go", "package main\n\nimport (\n\t\"net/url\"\n\t\"ejemplo.dev/app/internal/url\"\n\t\"ejemplo.dev/app\"\n\t\"ejemplo.dev/appx/internal/a\"\n)\n",
			[]string{"net/url=", "ejemplo.dev/app/internal/url=internal/url/", "ejemplo.dev/app=./", "ejemplo.dev/appx/internal/a="}},
		{"web/app.ts", "import { a } from './lib/dos'\nimport x from \"./lib\"\nimport 'react'\n// import y from './uno'\nconst z = require('./uno.js')\n",
			[]string{"./lib/dos=web/lib/dos.ts", "./lib=web/lib/index.ts", "./uno.js=web/uno.ts"}},
		{"pkg/a/m.py", "from ..b.cosa import New\nimport os, pkg.b\n# import pkg.b.cosa\n",
			[]string{"..b.cosa=pkg/b/cosa.py", "os=", "pkg.b=pkg/b/__init__.py"}},
		{"src/main/java/a/M.java", "package a;\nimport com.acme.New;\n", []string{"com.acme.New=src/main/java/com/acme/New.java"}},
		{"c/main.c", "#include \"util.h\"\n#include <api.h>\n#include <stdio.h>\n// #include \"util.h\"\n",
			[]string{"util.h=c/util.h", "api.h=include/api.h", "stdio.h="}},
		{"src/main.rs", "mod red;\nuse crate::red::Cliente;\n", []string{"red=src/red/mod.rs", "crate::red::Cliente=src/red/mod.rs"}},
		{"bin/x.rb", "require 'cosa'\n", []string{"cosa=lib/cosa.rb"}},
		// Nada se sale del proyecto.
		{"web/app.ts", "import a from '../../../etc/passwd'\n", []string{"../../../etc/passwd="}},
		{"c/main.c", "#include \"../../secreto.h\"\n", []string{"../../secreto.h="}},
		{"pkg/a/m.py", "from ........... import x\n", []string{"...........="}},
	} {
		var got []string
		for _, im := range ResolveImports(c.from, []byte(c.src), arbolDePrueba(files)) {
			to := im.Path
			if im.Dir {
				to += "/"
			}
			got = append(got, im.Name+"="+to)
		}
		if strings.Join(got, " ") != strings.Join(c.want, " ") {
			t.Errorf("%s: %v, quería %v", c.from, got, c.want)
		}
	}
}

// Miles de importaciones y líneas enormes no multiplican las preguntas al árbol.
func TestResolveImportsLimits(t *testing.T) {
	asked := 0
	tree := Tree{Stat: func(string) string { asked++; return "" }, Read: func(string) []byte { return nil }}
	var src strings.Builder
	for range 5000 {
		src.WriteString("import a from './x" + strings.Repeat("y", 5) + "'\n")
		src.WriteString("import java.a.b.C;\n")
	}
	src.WriteString(strings.Repeat("import './z' ", 100_000))
	got := ResolveImports("a.ts", []byte(src.String()), tree)
	if len(got) > maxModules || asked > maxModuleLookups {
		t.Errorf("%d importaciones y %d preguntas", len(got), asked)
	}
}

// Los alias del tsconfig más cercano llevan a su archivo: paths (también heredado y por references) y baseUrl.
func TestResolveImportsAlias(t *testing.T) {
	files := map[string]string{
		"web/tsconfig.json": `{
			// alias de siempre
			"extends": "./tsconfig.base",
			"compilerOptions": {"strict": true},
		}`,
		"web/tsconfig.base.json":  `{"compilerOptions": {"paths": {"@/*": ["./src/*"], "react": ["./node_modules/preact/compat"], "fuera/*": ["../../../*"]}}}`,
		"web/src/comp/Boton.tsx":  "",
		"web/src/util/index.ts":   "",
		"vite/tsconfig.json":      `{"files": [], "references": [{"path": "./tsconfig.app.json"}]}`,
		"vite/tsconfig.app.json":  `{"compilerOptions": {"baseUrl": ".", "paths": {"~/*": ["src/*"]}}}`,
		"vite/src/a.ts":           "",
		"base/jsconfig.json":      `{"compilerOptions": {"baseUrl": "src"}}`,
		"base/src/lib/dos.js":     "",
		"base/src/config.js":      "",
		"solo/src/comp/Boton.tsx": "",
	}
	for _, c := range []struct {
		from, src string
		want      []string
	}{
		{"web/src/app.tsx", "import B from '@/comp/Boton'\nimport u from \"@/util\"\nimport 'react'\nimport x from 'fuera/etc/passwd'\nimport n from '@/no/esta'\n",
			[]string{"@/comp/Boton=web/src/comp/Boton.tsx", "@/util=web/src/util/index.ts"}},
		{"vite/src/main.ts", "import a from '~/a'\nimport z from 'zod'\n", []string{"~/a=vite/src/a.ts"}},
		{"base/src/main.js", "import d from 'lib/dos'\nimport c from 'config'\nimport r from 'react-dom/client'\n",
			[]string{"lib/dos=base/src/lib/dos.js", "config=base/src/config.js"}},
		{"solo/src/app.tsx", "import B from '@/comp/Boton'\n", nil}, // sin tsconfig no se adivina
	} {
		var got []string
		for _, im := range ResolveImports(c.from, []byte(c.src), arbolDePrueba(files)) {
			got = append(got, im.Name+"="+im.Path)
		}
		if strings.Join(got, " ") != strings.Join(c.want, " ") {
			t.Errorf("%s: %v, quería %v", c.from, got, c.want)
		}
	}
}
