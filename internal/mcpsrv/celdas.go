package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Comentar una celda de un cuaderno o una fila de un CSV o TSV (docs/diseno/CAMBIOS-POR-CELDAS.md). Responder a ese hilo es
// cosa de «comment» con thread_id.

type commentCellInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Body     string `json:"body" jsonschema:"texto en Markdown"`
	Proposal int    `json:"proposal,omitempty" jsonschema:"número de la propuesta"`
	Change   uint64 `json:"change,omitempty" jsonschema:"N del cambio @N"`
	Path     string `json:"path" jsonschema:"archivo .ipynb, .csv o .tsv del cambio"`
	Cell     int    `json:"cell" jsonschema:"número de la celda, o de la fila sin contar el encabezado, desde 1"`
	Side     string `json:"side,omitempty" jsonschema:"new (por defecto) o old, para una que se quitó"`
	idemInput
}

// cellsDiff escribe en t las diferencias por celdas de path; sheet es la ruta del cambio o de la propuesta.
func (s *session) cellsDiff(ctx context.Context, t *text, sheet, path string, from int) error {
	var res struct {
		Text string `json:"text"`
	}
	if err := s.get(ctx, sheet+"/diff?cells=true&format=text&path="+url.QueryEscape(path), &res); err != nil {
		return err
	}
	t.open()
	t.line("Por celdas, %s:", t.path(path))
	t.longCode(res.Text, from, diffLimit, "cells")
	t.close()
	return nil
}

func registerCells(srv *mcp.Server, s *session) {
	addCreate(srv, "comment_cell", "Comentar una celda", "Abre un hilo sobre una celda de un cuaderno o una fila de un CSV o TSV de un cambio @N o de una propuesta (di solo uno). Para responder usa comment con thread_id.", s.commentCell)
}

func (s *session) commentCell(ctx context.Context, in commentCellInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if (in.Proposal > 0) == (in.Change > 0) {
		return "", errors.New("di exactamente uno: proposal o change")
	}
	if in.Path == "" || in.Cell < 1 {
		return "", errors.New("faltan path y cell (desde 1)")
	}
	if in.Side == "" {
		in.Side = "new"
	}
	body := map[string]any{"body": in.Body, "path": in.Path, "side": in.Side, "cell": in.Cell}
	var out postedComment
	if in.Proposal > 0 {
		err = s.post(ctx, base+"/proposals/"+strconv.Itoa(in.Proposal)+"/comments", body, &out)
		return "Comentado en la propuesta " + in.Project + "#" + strconv.Itoa(in.Proposal) + "." + out.ids("", true) + out.after("resolve_thread cierra el hilo; edit_comment lo corrige y delete_comment lo borra."), err
	}
	tx := strconv.FormatUint(in.Change, 10)
	err = s.post(ctx, base+"/changes/"+tx+"/comments", body, &out)
	return "Comentado en " + in.Project + " @" + tx + "." + out.ids("", true) + out.after("resolve_thread cierra el hilo; edit_comment lo corrige y delete_comment lo borra."), err
}
