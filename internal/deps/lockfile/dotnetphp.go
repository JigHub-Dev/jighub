package lockfile

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
)

// composer.lock (PHP) y packages.lock.json (NuGet).

// jsonKeys devuelve las claves de un objeto; composer a veces escribe [] por un objeto vacío.
func jsonKeys(raw json.RawMessage) []string {
	var m map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return slices.Collect(maps.Keys(m))
}

// composer.lock no dice qué es directo: se infiere.
func parseComposer(ctx context.Context, b *builder, data []byte) error {
	type pkg struct {
		Name    string          `json:"name"`
		Version string          `json:"version"`
		Require json.RawMessage `json:"require"`
		License []string        `json:"license"` // varias: se puede elegir
	}
	var lock struct {
		Packages []pkg `json:"packages"`
		Dev      []pkg `json:"packages-dev"`
	}
	if err := readJSON(data, &lock); err != nil {
		return err
	}
	all := append(slices.Clip(lock.Packages), lock.Dev...)
	ids := make([]int, len(all))
	for n, p := range all {
		version := p.Version
		if len(version) > 1 && version[0] == 'v' && version[1] >= '0' && version[1] <= '9' {
			version = version[1:]
		}
		ids[n] = b.add(strings.ToLower(p.Name), version, n >= len(lock.Packages))
		b.license(ids[n], strings.Join(p.License[:min(len(p.License), 10)], " OR "))
	}
	for n, p := range all {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		if ids[n] < 0 {
			continue
		}
		for _, name := range jsonKeys(p.Require) { // "php" y "ext-*" no están en la lista: no enlazan
			b.edgeName(ids[n], strings.ToLower(name))
		}
	}
	b.inferDirect()
	return nil
}

// packages.lock.json repite los paquetes por cada plataforma de destino; "Project" son los proyectos propios.
func parseNuGet(ctx context.Context, b *builder, data []byte) error {
	type pkg struct {
		Type         string          `json:"type"`
		Resolved     string          `json:"resolved"`
		Dependencies json.RawMessage `json:"dependencies"`
	}
	var lock struct {
		Version      int                       `json:"version"`
		Dependencies map[string]map[string]pkg `json:"dependencies"`
	}
	if err := readJSON(data, &lock); err != nil {
		return err
	}
	if lock.Version == 0 && lock.Dependencies == nil {
		return errors.New("no es un packages.lock.json de NuGet") // idioma: no
	}
	seen := 0
	for _, target := range slices.Sorted(maps.Keys(lock.Dependencies)) {
		packages := lock.Dependencies[target]
		names := slices.Sorted(maps.Keys(packages))
		ids := make(map[string]int, len(names)) // NuGet no distingue mayúsculas
		for _, name := range names {
			p := packages[name]
			if p.Type == "Project" {
				continue
			}
			i := b.add(name, p.Resolved, false)
			if p.Type == "Direct" {
				b.direct(i)
			}
			if i >= 0 {
				ids[strings.ToLower(name)] = i
			}
		}
		for _, name := range names {
			if seen++; seen%1024 == 0 && ctx.Err() != nil {
				return ctx.Err()
			}
			from, ok := ids[strings.ToLower(name)]
			if !ok {
				continue
			}
			for _, dep := range jsonKeys(packages[name].Dependencies) {
				if to, ok := ids[strings.ToLower(dep)]; ok {
					b.edge(from, to)
				}
			}
		}
	}
	return nil
}
