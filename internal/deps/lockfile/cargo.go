package lockfile

import (
	"context"
	"strings"
)

// Cargo.lock. Los paquetes sin "source" son del propio espacio de trabajo (o carpetas locales): no se listan y lo que
// requieren es directo. No distingue dependencias de desarrollo.
func parseCargo(ctx context.Context, b *builder, data []byte) error {
	packages, err := readTOMLPackages(ctx, b, data)
	if err != nil {
		return err
	}
	ids := make([]int, len(packages))
	for n, p := range packages {
		ids[n] = -1
		if tomlString(p.top["source"]) != "" {
			ids[n] = b.add(tomlString(p.top["name"]), tomlString(p.top["version"]), false)
		}
	}
	for n, p := range packages {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		own := tomlString(p.top["source"]) == ""
		deps, _ := p.top["dependencies"].([]any)
		for _, d := range deps {
			// "nombre", "nombre versión" o "nombre versión (origen)"
			name, rest, _ := strings.Cut(tomlString(d), " ")
			version, _, _ := strings.Cut(rest, " ")
			switch {
			case version != "" && own:
				b.direct(b.find(name, version))
			case version != "":
				b.edge(ids[n], b.find(name, version))
			case own:
				b.directName(name)
			default:
				b.edgeName(ids[n], name)
			}
		}
	}
	return nil
}
