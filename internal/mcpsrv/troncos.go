package mcpsrv

// Los troncos de un proyecto (las ramas de versión de jig) desde MCP, como `jh troncos`. Llevar un cambio a uno es graft_change
// (llevar.go). Todo lo decide /api/v1. Nombres, propósitos y motivos son texto ajeno.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type trunkListInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"uno, para verlo por dentro; sin él, la lista"`
	textInput
}

type trunkManageInput struct {
	Project   string `json:"project" jsonschema:"org/proyecto"`
	Action    string `json:"action" jsonschema:"create o close"`
	Name      string `json:"name" jsonschema:"nombre del tronco, por ejemplo v1"`
	Purpose   string `json:"purpose,omitempty" jsonschema:"solo en create: para qué es, en una línea; queda en la historia"`
	Origin    string `json:"origin,omitempty" jsonschema:"solo en create: @N o tronco@N del que nace; sin él, la punta de principal"`
	Keep      bool   `json:"keep,omitempty" jsonschema:"solo en create: true para que jig no lo cierre por inactividad"`
	Reason    string `json:"reason,omitempty" jsonschema:"solo en close: por qué se cierra"`
	GraftedTo string `json:"grafted_to,omitempty" jsonschema:"solo en close: el tronco donde terminó el trabajo"`
	idemInput
}

type trunkSheet struct {
	Name    string `json:"name"`
	Purpose string `json:"purpose"`
	State   string `json:"state"`
	Tip     uint64 `json:"tip"`
	Green   uint64 `json:"green"`
	Ahead   uint64 `json:"ahead"`
	Unknown bool   `json:"ahead_unknown"`
	Owner   string `json:"owner"`
	// Grafts son los injertos que salieron de él y los que entraron (to_trunk es él).
	Grafts []struct {
		FromTrunk string `json:"from_trunk"`
		FromTx    uint64 `json:"from_tx"`
		FromTo    uint64 `json:"from_to"`
		ToTrunk   string `json:"to_trunk"`
		ToTx      uint64 `json:"to_tx"`
		Exact     bool   `json:"exact"`
	} `json:"grafts"`
}

func registerTrunks(srv *mcp.Server, s *session) {
	add(srv, "list_trunks", "Ver los troncos", "Los troncos de un proyecto (principal, los de versiones y los de propuestas). Con trunk, ese por dentro: lo que falta por llevar de él y sus últimos cambios.", true, s.listTrunks)
	addCreate(srv, "manage_trunk", "Crear o cerrar un tronco", "Con action: «create» (name y purpose; son pocos por proyecto) o «close» (name; queda de solo lectura y no se reabre). Hazlo solo si te lo pidieron. Pide project.land y project.trunks, que la persona marca.", s.manageTrunk)
}

// shownGrafts son los injertos que se nombran de un tronco.
const shownGrafts = 20

func (s *session) trunkLine(t *text, v trunkSheet) string {
	state := "abierto"
	if v.State == "closed" {
		state = "cerrado"
	}
	line := "- " + t.path(v.Name) + " (" + state + ") @" + strconv.FormatUint(v.Tip, 10)
	if v.Green > 0 {
		line += ", verde @" + strconv.FormatUint(v.Green, 10)
	}
	switch {
	case v.Unknown:
		line += ", no se sabe qué falta por llevar (su origen falta o está roto)"
	case v.Ahead > 0:
		line += ", faltan por llevar " + strconv.FormatUint(v.Ahead, 10)
	}
	if v.Owner != "" {
		line += ", de " + t.inline(v.Owner, 80)
	}
	if v.Purpose != "" {
		line += ": " + t.inline(v.Purpose, 200)
	}
	return line
}

func (s *session) listTrunks(ctx context.Context, in trunkListInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	name := strings.TrimSpace(in.Trunk)
	if name == "" {
		var d struct {
			Trunks []trunkSheet `json:"trunks"`
			Data   []trunkSheet `json:"data"`
			Open   int          `json:"open"`
			Max    int          `json:"max"`
		}
		if err := s.get(ctx, base+"/trunks?limit=100", &d); err != nil {
			return "", err
		}
		t.line("Troncos de %s:", in.Project)
		t.open()
		for _, v := range append(d.Trunks, d.Data...) {
			t.line("%s", s.trunkLine(t, v))
		}
		t.close()
		if d.Max > 0 {
			t.line("Abiertos: %d de %d.", d.Open, d.Max)
		}
		return t.finish(), nil
	}
	if name == "." || name == ".." {
		return "", errors.New("«trunk» es el nombre de un tronco")
	}
	var d struct {
		Trunk   trunkSheet `json:"trunk"`
		Pending []struct {
			From uint64 `json:"from"`
			To   uint64 `json:"to"`
		} `json:"pending"`
		PendingTo string `json:"pending_to"`
		Changes   []struct {
			Tx     uint64 `json:"tx"`
			Agent  string `json:"agent"`
			Motive string `json:"motive"`
		} `json:"changes"`
		Truncated   bool `json:"truncated"`
		LastRelease *struct {
			Tag        string `json:"tag"`
			Tx         uint64 `json:"tx"`
			Unreleased uint64 `json:"unreleased"`
		} `json:"last_release"`
	}
	if err := s.get(ctx, base+"/trunks/"+url.PathEscape(name), &d); err != nil {
		return "", err
	}
	t.open()
	t.line("%s", s.trunkLine(t, d.Trunk))
	if v := d.LastRelease; v != nil {
		t.line("Última versión: %s en @%d; cambios después sin publicar: %d.", t.inline(v.Tag, 80), v.Tx, v.Unreleased)
	}
	var missing []string
	for _, g := range d.Pending {
		r := "@" + strconv.FormatUint(g.From, 10)
		if g.To > g.From {
			r += "..@" + strconv.FormatUint(g.To, 10)
		}
		missing = append(missing, r)
	}
	if len(missing) > 0 {
		t.line("Sin llevar a %s: %s", t.path(d.PendingTo), strings.Join(missing, ", "))
	}
	carried := 0
	for _, g := range d.Trunk.Grafts {
		if g.ToTrunk != d.Trunk.Name || carried == shownGrafts {
			continue
		}
		carried++
		from := "@" + strconv.FormatUint(g.FromTx, 10)
		if g.FromTo > g.FromTx {
			from += "..@" + strconv.FormatUint(g.FromTo, 10)
		}
		edited := ""
		if !g.Exact {
			edited = " (con ediciones)"
		}
		t.line("Llevado aquí: %s%s → @%d%s", t.path(g.FromTrunk), from, g.ToTx, edited)
	}
	for _, c := range d.Changes {
		t.line("@%d %s: %s", c.Tx, t.inline(c.Agent, 80), t.inline(c.Motive, 200))
	}
	t.close()
	if d.Truncated {
		t.line("Hay más: salen los %d últimos cambios. Todos: list_changes con trunk=%q.", len(d.Changes), name)
	}
	return t.finish(), nil
}

func (s *session) manageTrunk(ctx context.Context, in trunkManageInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || name == "." || name == ".." {
		return "", errors.New("«name» es el nombre del tronco")
	}
	switch in.Action {
	case "create":
		if strings.TrimSpace(in.Purpose) == "" {
			return "", errors.New("falta purpose: para qué es el tronco")
		}
		if err := s.post(ctx, base+"/trunks", map[string]any{"name": name, "purpose": in.Purpose, "origin": in.Origin, "keep": in.Keep}, nil); err != nil {
			return "", err
		}
		return "Creado el tronco " + name + " en " + in.Project + ". Para trabajar en él: jig start \"tarea\" --trunk " + name, nil
	case "close":
		if err := s.post(ctx, base+"/trunks/"+url.PathEscape(name)+"/close", map[string]any{"reason": in.Reason, "grafted_to": in.GraftedTo}, nil); err != nil {
			return "", err
		}
		return "Cerrado el tronco " + name + " de " + in.Project + ". No se vuelve a abrir.", nil
	}
	return "", errors.New("«action» es create o close")
}
