package lockfile

import (
	"context"
	"slices"
	"strconv"
	"strings"
)

// go.mod: los "require" (con "// indirect") y los "replace". go.sum no sirve: lista versiones que no se usan.

type goModule struct {
	path, version string
	indirect      bool
}

func goToken(s string) string {
	if strings.HasPrefix(s, `"`) || strings.HasPrefix(s, "`") {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
	}
	return s
}

func parseGoMod(ctx context.Context, b *builder, data []byte) error {
	var (
		requires []goModule
		replaces = map[string]goModule{} // "ruta@versión"; versión vacía: todas
		block    string
	)
	directive := func(verb string, f []string, comment string) {
		switch verb {
		case "require":
			if len(f) < 2 {
				return
			}
			if len(requires) >= maxPackages {
				b.truncated = true
				return
			}
			requires = append(requires, goModule{goToken(f[0]), goToken(f[1]), strings.HasPrefix(comment, "indirect")})
		case "replace":
			arrow := slices.Index(f, "=>")
			if arrow < 1 || arrow+1 >= len(f) || len(replaces) >= maxPackages {
				return
			}
			var oldVersion, newVersion string
			if arrow > 1 {
				oldVersion = goToken(f[1])
			}
			if arrow+2 < len(f) {
				newVersion = goToken(f[arrow+2]) // sin versión es una carpeta local
			}
			replaces[goToken(f[0])+"@"+oldVersion] = goModule{path: goToken(f[arrow+1]), version: newVersion}
		}
	}
	err := eachLine(ctx, data, func(line string) {
		code, comment, _ := strings.Cut(line, "//")
		f := strings.Fields(code)
		if len(f) == 0 {
			return
		}
		comment = strings.TrimSpace(comment)
		switch {
		case block != "" && f[0] == ")":
			block = ""
		case block != "":
			directive(block, f, comment)
		case len(f) == 2 && f[1] == "(":
			block = f[0]
		case len(f) == 1 && strings.HasSuffix(f[0], "("):
			block = strings.TrimSuffix(f[0], "(")
		default:
			directive(f[0], f[1:], comment)
		}
	})
	if err != nil {
		return err
	}
	for _, r := range requires {
		path, version := r.path, r.version
		to, ok := replaces[path+"@"+version]
		if !ok {
			to, ok = replaces[path+"@"]
		}
		if ok {
			if to.version == "" {
				continue
			}
			path, version = to.path, to.version
		}
		i := b.add(path, strings.TrimPrefix(version, "v"), false)
		if !r.indirect {
			b.direct(i)
		}
	}
	return nil
}
