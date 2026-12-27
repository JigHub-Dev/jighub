package mcpsrv

// Lo que dejaron las importaciones que no terminaron: /api/v1/instance/import-leftovers.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerImportLeftoverTools(srv *mcp.Server, s *session) {
	add(srv, "instance_import_leftovers", "Importaciones sin terminar", "Lo que dejaron en jig las importaciones que no terminaron y que sigue contando en la cuota. Solo el administrador de la instalación, con token sin recortar e instance.manage.", true, s.instanceImportLeftovers)
	add(srv, "forget_import_leftover", "Quitar un apunte de importación", "Quita el apunte de una importación sin terminar (deja de contar en la cuota; en jig no borra). Solo si te lo pidieron. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.forgetImportLeftover)
}

type instanceImportLeftoversIn struct{}

type forgetImportLeftoverIn struct {
	ID string `json:"id" jsonschema:"identificador, como lo da instance_import_leftovers"`
}

func (s *session) instanceImportLeftovers(ctx context.Context, _ instanceImportLeftoversIn) (string, error) {
	var out struct {
		Leftovers []struct {
			ID         string `json:"id"`
			JigProject string `json:"jig_project"`
			Requested  string `json:"requested_at"`
			Why        string `json:"why"`
		} `json:"leftovers"`
	}
	if err := s.get(ctx, "/api/v1/instance/import-leftovers", &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(out.Leftovers) == 0 {
		t.line("No hay importaciones sin terminar.")
	}
	for _, l := range out.Leftovers {
		t.line("%s %s (pedida %s) %s", l.ID, l.JigProject, l.Requested, l.Why)
	}
	return t.finish(), nil
}

func (s *session) forgetImportLeftover(ctx context.Context, in forgetImportLeftoverIn) (string, error) {
	if in.ID == "" || in.ID == "." || in.ID == ".." || strings.ContainsAny(in.ID, "/?#%") {
		return "", errors.New("«id» es el identificador que da instance_import_leftovers")
	}
	var out struct {
		JigProject string `json:"jig_project"`
	}
	if err := s.call(ctx, http.MethodDelete, "/api/v1/instance/import-leftovers/"+url.PathEscape(in.ID), nil, &out); err != nil {
		return "", err
	}
	return s.dice("Apunte quitado. En jig no se ha borrado nada de «") + out.JigProject + "».", nil
}
