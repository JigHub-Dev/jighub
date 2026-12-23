package mcpsrv

// «Llevar al unirse» (docs/diseno/LLEVAR-AL-UNIR.md): pedir que una propuesta llegue a troncos de versión y ver dónde está.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type backportInput struct {
	Project  string   `json:"project" jsonschema:"organización/proyecto"`
	Proposal int      `json:"proposal" jsonschema:"número de la propuesta"`
	Trunks   []string `json:"trunks,omitempty" jsonschema:"troncos de versión a los que debe llegar"`
	Cancel   string   `json:"cancel,omitempty" jsonschema:"tronco que ya no quieres"`
	idemInput
}

func registerBackport(srv *mcp.Server, s *session) {
	addCreate(srv, "backport_proposal", "Llevar una propuesta a versiones", "Pide que una propuesta llegue a troncos de versión al unirse (o ya, si entró), a tu nombre. Sin trunks ni cancel, dónde está y a cuáles se puede. Pídelo solo si te lo pidieron. Pide project.land.", s.backportProposal)
}

func (s *session) backportProposal(ctx context.Context, in backportInput) (string, error) {
	path, err := proposalPath(in.Project, in.Proposal)
	if err != nil {
		return "", err
	}
	path += "/backports"
	var out struct {
		MergedTx uint64 `json:"merged_tx"`
		InTrunks []struct {
			Trunk string `json:"trunk"`
			As    uint64 `json:"as"`
		} `json:"in_trunks"`
		Requests []struct {
			Trunk  string `json:"trunk"`
			State  string `json:"state"`
			As     uint64 `json:"as"`
			Reason string `json:"reason"`
		} `json:"requests"`
		Available []string `json:"available"`
	}
	switch {
	case len(in.Trunks) > 0 && in.Cancel != "":
		return "", errors.New("usa «trunks» o «cancel», no los dos a la vez")
	case len(in.Trunks) > 0:
		err = s.post(ctx, path, map[string]any{"trunks": in.Trunks}, &out)
	case in.Cancel != "":
		err = s.call(ctx, http.MethodDelete, path+"?trunk="+url.QueryEscape(in.Cancel), nil, &out)
	default:
		err = s.get(ctx, path, &out)
	}
	if err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	name := in.Project + "#" + strconv.Itoa(in.Proposal)
	if out.MergedTx > 0 {
		t.line("La propuesta %s entró como @%d.", name, out.MergedTx)
	} else {
		t.line("La propuesta %s todavía no ha entrado.", name)
	}
	t.open()
	for _, x := range out.InTrunks {
		if x.As > 0 {
			t.line("Ya está en %s como @%d.", t.inline(x.Trunk, 80), x.As)
		} else {
			t.line("Ya está en %s.", t.inline(x.Trunk, 80))
		}
	}
	for _, x := range out.Requests {
		said := "se llevará al unirse"
		switch {
		case x.State == "done" && x.As > 0:
			said = "entró como @" + strconv.FormatUint(x.As, 10)
		case x.State == "done":
			said = "ya tenía ese contenido"
		case x.State == "held":
			said = "espera la aprobación de una zona protegida"
		case x.State == "failed":
			said = "no entró: " + t.inline(x.Reason, 400)
		case x.Reason != "":
			said = "en espera, se vuelve a probar solo: " + t.inline(x.Reason, 400)
		case out.MergedTx > 0:
			said = "llevándose; vuelve a mirar en un momento"
		}
		t.line("Pedido para %s: %s.", t.inline(x.Trunk, 80), strings.TrimSuffix(said, "."))
	}
	if len(out.Available) > 0 {
		t.line("Se puede pedir: %s.", t.inline(strings.Join(out.Available, ", "), 400))
	}
	t.close()
	return t.finish(), nil
}
