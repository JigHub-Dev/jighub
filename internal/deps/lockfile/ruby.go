package lockfile

import (
	"context"
	"strings"
)

// Gemfile.lock. Las gemas de "PATH" son del propio árbol: no se listan y lo que requieren es directo. No distingue
// grupos de desarrollo.
func parseGemfile(ctx context.Context, b *builder, data []byte) error {
	type need struct {
		from int
		own  bool
		name string
	}
	var (
		needs   []need
		section string
		from    = -1
	)
	push := func(n need) {
		if len(needs) >= maxEdges {
			b.truncated = true
			return
		}
		needs = append(needs, n)
	}
	err := eachLine(ctx, data, func(line string) {
		indent, text := indentOf(line)
		if text == "" {
			return
		}
		if indent == 0 {
			section, from = text, -1
			return
		}
		name, rest, _ := strings.Cut(text, " ")
		switch section {
		case "GEM", "GIT", "PATH":
			switch {
			case indent == 4:
				from = -1
				if section != "PATH" {
					// "1.16.0-x86_64-linux": lo que sigue al guion es la plataforma.
					version, _, _ := strings.Cut(strings.Trim(rest, "()"), "-")
					from = b.add(name, version, false)
				}
			case indent == 6:
				push(need{from, section == "PATH", name})
			}
		case "DEPENDENCIES":
			if indent == 2 {
				push(need{-1, true, strings.TrimSuffix(name, "!")})
			}
		}
	})
	if err != nil {
		return err
	}
	for n, d := range needs {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		if d.own {
			b.directName(d.name)
		} else {
			b.edgeName(d.from, d.name)
		}
	}
	return nil
}
