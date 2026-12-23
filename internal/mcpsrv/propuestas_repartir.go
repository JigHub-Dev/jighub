package mcpsrv

// Repartir una propuesta grande en varias pequeñas (GET y POST /api/v1/.../proposals/{n}/split). Sin grupos, da los archivos.

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type splitProposalGroup struct {
	Title string   `json:"title" jsonschema:"título de la propuesta que saldrá de este grupo"`
	Body  string   `json:"body,omitempty" jsonschema:"por qué, en Markdown"`
	Paths []string `json:"paths" jsonschema:"archivos de la propuesta que se lleva; una ruta acabada en / se lleva la carpeta"`
}

type splitProposalInput struct {
	textInput
	Project  string               `json:"project" jsonschema:"org/proyecto"`
	Proposal int                  `json:"proposal" jsonschema:"número de la propuesta"`
	Groups   []splitProposalGroup `json:"groups,omitempty" jsonschema:"los grupos, en orden; sin ellos solo se enseñan los archivos con su tamaño"`
	Version  int                  `json:"version,omitempty" jsonschema:"con groups, obligatorio: la versión que miraste; si ya hay otra, no se reparte"`
	Chained  bool                 `json:"chained,omitempty" jsonschema:"cada grupo encima del anterior (cadena de hasta 5); sin él, independientes"`
	idemInput
}

func registerSplit(srv *mcp.Server, s *session) {
	addCreate(srv, "split_proposal", "Repartir una propuesta", "Reparte una propuesta grande en varias por grupos de archivos, todas o ninguna. Sin groups dice qué archivos tiene. Repártela solo si te lo pidieron. La tuya, o cualquiera si puedes unir.", s.splitProposal)
}

func (s *session) splitProposal(ctx context.Context, in splitProposalInput) (string, error) {
	path, err := proposalPath(in.Project, in.Proposal)
	if err != nil {
		return "", err
	}
	path += "/split"
	name := in.Project + "#" + strconv.Itoa(in.Proposal)
	if len(in.Groups) == 0 {
		var out struct {
			Version   int `json:"version"`
			MaxGroups int `json:"max_groups"`
			MaxChain  int `json:"max_chain"`
			Files     []struct {
				Path    string `json:"path"`
				OldPath string `json:"old_path"`
				Op      string `json:"op"`
				Added   int    `json:"added"`
				Removed int    `json:"removed"`
				Size    int64  `json:"size"`
				Binary  bool   `json:"binary"`
			} `json:"files"`
		}
		if err := s.get(ctx, path, &out); err != nil {
			return "", err
		}
		t := newText(ctx, in.textInput)
		t.line("Propuesta %s, versión %d: %d archivos. Hasta %d grupos; encadenadas caben %d.", name, out.Version, len(out.Files), out.MaxGroups, out.MaxChain)
		t.open()
		for _, f := range out.Files {
			from := ""
			if f.OldPath != "" {
				from = " (antes " + t.path(f.OldPath) + ")"
			}
			note := ""
			if f.Binary {
				note = ", binario"
			}
			t.line("%s%s · %s +%d −%d, %d bytes%s", t.path(f.Path), from, oneLine(f.Op, 10), f.Added, f.Removed, f.Size, note)
		}
		t.close()
		t.line("Para repartirla: split_proposal con version=%d y groups (title, paths).", out.Version)
		return t.finish(), nil
	}
	if in.Version < 1 {
		return "", errors.New("falta «version»: la versión de la propuesta que miraste (la da split_proposal sin groups)")
	}
	var out struct {
		Into []struct {
			Number int `json:"number"`
			Files  int `json:"files"`
		} `json:"into"`
		Remaining []string `json:"remaining"`
		Closed    bool     `json:"closed"`
	}
	if err := s.post(ctx, path, map[string]any{"version": in.Version, "chained": in.Chained, "groups": in.Groups}, &out); err != nil {
		return "", err
	}
	var made []string
	for _, p := range out.Into {
		made = append(made, "#"+strconv.Itoa(p.Number)+" ("+strconv.Itoa(p.Files)+" archivos)")
	}
	rest := "La original quedó vacía y se cerró."
	if !out.Closed {
		rest = "Los " + strconv.Itoa(len(out.Remaining)) + " archivos sin grupo se quedan en " + name + "."
	}
	return "Repartida " + name + " en " + strings.Join(made, ", ") + ". " + rest, nil
}
