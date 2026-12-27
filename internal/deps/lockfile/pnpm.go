package lockfile

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// pnpm-lock.yaml, lockfileVersion 6 (pnpm 8) y 9 (pnpm 9 en adelante). En la 9 los paquetes están en "packages" y sus
// dependencias en "snapshots"; en la 6 todo va en "packages".

type pnpmDep struct {
	entry, name, ref string
	dev              bool
}

// pnpmBase quita la barra inicial (v6) y el sufijo de pares "(react@18.2.0)".
func pnpmBase(key string) string {
	key = strings.TrimPrefix(key, "/")
	if i := strings.IndexByte(key, '('); i >= 0 {
		key = key[:i]
	}
	return key
}

func pnpmDepSection(s string) bool {
	return s == "dependencies" || s == "devDependencies" || s == "optionalDependencies"
}

func parsePnpm(ctx context.Context, b *builder, data []byte) error {
	var (
		version    string
		entries    []string
		roots      []pnpmDep
		deps       []pnpmDep
		versionOf  = map[string]string{} // campo "version" de entradas que no vienen del registro
		nameOf     = map[string]string{}
		knownEntry = map[string]bool{}
	)
	addRoot := func(section, name, ref string) {
		if len(roots) >= maxEdges {
			b.truncated = true
			return
		}
		roots = append(roots, pnpmDep{name: name, ref: ref, dev: section == "devDependencies"})
	}
	err := walkYAML(ctx, b, data, func(k []string, value string) {
		switch {
		case len(k) == 1 && k[0] == "lockfileVersion":
			version = value
		case k[0] == "packages" || k[0] == "snapshots":
			switch {
			case len(k) == 2:
				if knownEntry[k[1]] {
					return
				}
				if len(entries) >= 4*maxPackages {
					b.truncated = true
					return
				}
				knownEntry[k[1]] = true
				entries = append(entries, k[1])
			case len(k) == 3 && k[2] == "version":
				versionOf[pnpmBase(k[1])] = value
			case len(k) == 3 && k[2] == "name":
				nameOf[pnpmBase(k[1])] = value
			case len(k) == 4 && (k[2] == "dependencies" || k[2] == "optionalDependencies"):
				if len(deps) >= maxEdges {
					b.truncated = true
					return
				}
				deps = append(deps, pnpmDep{entry: k[1], name: k[3], ref: value})
			}
		case k[0] == "importers":
			if len(k) == 5 && pnpmDepSection(k[2]) && k[4] == "version" {
				addRoot(k[2], k[3], value)
			}
		case len(k) == 3 && pnpmDepSection(k[0]) && k[2] == "version": // v6 con un solo proyecto
			addRoot(k[0], k[1], value)
		}
	})
	if err != nil {
		return err
	}
	if version == "" {
		return errors.New("falta lockfileVersion") // idioma: no
	}
	if v, err := strconv.ParseFloat(version, 64); err != nil || v < 6 {
		return fmt.Errorf("lockfileVersion %.20q no soportada", version) // idioma: no
	}

	ids := make(map[string]int, len(entries))
	for n, key := range entries {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		base := pnpmBase(key)
		if len(base) < 2 {
			continue
		}
		at := strings.IndexByte(base[1:], '@') + 1 // la primera tras el ámbito: las URL llevan más
		if at <= 0 {
			continue
		}
		name, ver := base[:at], base[at+1:]
		if !registryVersion(ver) {
			ver = versionOf[base]
			if nameOf[base] != "" {
				name = nameOf[base]
			}
		}
		if i := b.add(name, ver, false); i >= 0 {
			ids[key] = i
		}
	}
	lookup := func(name, ref string) int {
		for {
			// El último caso es un alias: la referencia ya trae el nombre real.
			for _, key := range []string{name + "@" + ref, "/" + name + "@" + ref, ref, "/" + ref} {
				if i, ok := ids[key]; ok {
					return i
				}
			}
			i := strings.IndexByte(ref, '(')
			if i < 0 {
				return -1
			}
			ref = ref[:i]
		}
	}
	for n, d := range deps {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		if from, ok := ids[d.entry]; ok {
			b.edge(from, lookup(d.name, d.ref))
		}
	}
	var prod, dev []int
	for _, r := range roots {
		i := lookup(r.name, r.ref)
		b.direct(i)
		if r.dev {
			dev = append(dev, i)
		} else {
			prod = append(prod, i)
		}
	}
	b.markDev(prod, dev)
	return nil
}
