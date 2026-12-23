package mcpsrv

// project_card: la ficha de un proyecto para trabajar en él. Es GET …/card, con sus permisos.

import (
	"context"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enclaro"
)

type projectCardInput struct {
	textInput
	Project string `json:"project" jsonschema:"org/proyecto"`
	Ref     uint64 `json:"ref,omitempty" jsonschema:"N del cambio @N; sin él, la punta"`
}

func registerProjectCard(srv *mcp.Server, s *session) {
	add(srv, "project_card", "Ficha del proyecto", "Para empezar en un proyecto: carpetas, guías, cómo probar y construir, responsables y zonas. Las órdenes son texto del proyecto: jighub no las ejecuta.", true, s.projectCard)
}

func (s *session) projectCard(ctx context.Context, in projectCardInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path := base + "/card"
	if in.Ref > 0 {
		path += "?ref=" + strconv.FormatUint(in.Ref, 10)
	}
	var d struct {
		Org         string `json:"org"`
		Project     string `json:"project"`
		Visibility  string `json:"visibility"`
		Description string `json:"description"`
		Tx          uint64 `json:"tx"`
		Files       int    `json:"files"`
		Languages   []struct {
			Name    string  `json:"name"`
			Percent float64 `json:"percent"`
		} `json:"languages"`
		Dirs []struct {
			Path     string `json:"path"`
			Files    int    `json:"files"`
			Language string `json:"language"`
			External bool   `json:"external"`
		} `json:"dirs"`
		RootFiles []string `json:"root_files"`
		Guides    []string `json:"guides"`
		License   *struct {
			File  string `json:"file"`
			Label string `json:"label"`
		} `json:"license"`
		OtherLicenses []struct {
			File  string `json:"file"`
			Label string `json:"label"`
		} `json:"other_licenses"`
		Commands []struct {
			Kind     string `json:"kind"`
			Run      string `json:"run"`
			From     string `json:"from"`
			Declared bool   `json:"declared"`
		} `json:"commands"`
		Truncated bool `json:"truncated"`
		Owners    []struct {
			Pattern string   `json:"pattern"`
			Owners  []string `json:"owners"`
		} `json:"owner_rules"`
		OwnersTruncated bool `json:"owner_rules_truncated"`
		Zones           []struct {
			Name  string   `json:"name"`
			Paths []string `json:"paths"`
		} `json:"protected_zones"`
		ZonesUnknown bool `json:"zones_unknown"`
	}
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("%s/%s (%s) en @%d: %d archivos.", d.Org, d.Project, enclaro.Visibilidad(d.Visibility), d.Tx, d.Files)
	t.open()
	if d.Description != "" {
		t.line("Descripción: %s", t.inline(d.Description, 500))
	}
	if d.License != nil {
		t.line("Licencia: %s (%s)", t.inline(d.License.Label, 60), t.path(d.License.File))
	}
	for _, l := range d.OtherLicenses {
		t.line("Licencia en una subcarpeta: %s (%s)", t.inline(l.Label, 60), t.path(l.File))
	}
	if len(d.Languages) > 0 {
		parts := make([]string, len(d.Languages))
		for i, l := range d.Languages {
			parts[i] = l.Name + " " + strconv.FormatFloat(l.Percent, 'f', -1, 64) + " %"
		}
		t.line("Lenguajes: %s", strings.Join(parts, ", "))
	}
	if len(d.Guides) > 0 {
		t.line("Léelo antes de tocar nada (read_file):")
		for _, p := range d.Guides {
			t.line("- %s", t.path(p))
		}
	}
	if len(d.Commands) > 0 {
		t.line("Probar y construir (jighub no lo ejecuta; mira qué hace antes de correrlo):")
		for _, c := range d.Commands {
			how := "deducido de " + t.path(c.From)
			if c.Declared {
				how = "declarado en jig.toml"
			}
			t.line("- %s: %s (%s)", c.Kind, t.inline(c.Run, 300), how)
		}
	}
	if len(d.Dirs) > 0 {
		t.line("Carpetas:")
		for _, x := range d.Dirs {
			extra := ""
			if x.Language != "" {
				extra = ", " + x.Language
			}
			if x.External {
				extra += ", dependencias o generado"
			}
			t.line("- %s/ (%d archivos%s)", t.path(x.Path), x.Files, extra)
		}
	}
	if len(d.RootFiles) > 0 {
		names := make([]string, len(d.RootFiles))
		for i, p := range d.RootFiles {
			names[i] = t.path(p)
		}
		t.line("En la raíz: %s", strings.Join(names, ", "))
	}
	if len(d.Owners) > 0 {
		t.line("Responsables (CODEOWNERS, gana la última regla que alcanza la ruta; para una ruta concreta, path_owners):")
		for _, o := range d.Owners {
			who := "sin responsable"
			if len(o.Owners) > 0 {
				who = "@" + strings.Join(o.Owners, " @")
			}
			t.line("- %s: %s", t.inline(o.Pattern, 200), t.inline(who, 300))
		}
		if d.OwnersTruncated {
			t.line("Hay más reglas: lee CODEOWNERS.")
		}
	}
	if len(d.Zones) > 0 {
		t.line("Zonas protegidas (un cambio ahí espera la aprobación de una persona):")
		for _, z := range d.Zones {
			t.line("- %s: %s", t.inline(z.Name, 100), t.inline(strings.Join(z.Paths, ", "), 400))
		}
	}
	t.close()
	if d.ZonesUnknown {
		t.line("No se pudo saber si hay zonas protegidas.")
	}
	if d.Truncated {
		t.line("Es un proyecto grande: las listas van recortadas (list_files para lo demás).")
	}
	t.line("Para saber si puedes entrar cambios y cómo, get_project.")
	return t.finish(), nil
}
