package mcpsrv

// Informes de estado de un tablero en MCP. Todo lo decide /api/v1: publicar pide org.project.create; borrar uno lo hace una
// persona y por eso aquí no está.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type boardUpdatesInput struct {
	boardRef
	cursorInput
	textInput
	restInput // corte.go
}

type boardUpdatePostInput struct {
	idemInput
	boardRef
	Status   string `json:"status" jsonschema:"on_track, at_risk, off_track, complete o inactive"`
	Body     string `json:"body,omitempty" jsonschema:"qué pasó y qué falta, hasta 4000 caracteres"`
	StartsOn string `json:"starts_on,omitempty" jsonschema:"inicio, AAAA-MM-DD"`
	TargetOn string `json:"target_on,omitempty" jsonschema:"fecha prevista, AAAA-MM-DD"`
}

func registerBoardUpdates(srv *mcp.Server, s *session) {
	add(srv, "list_board_updates", "Informes de un tablero", "Los informes de estado de un tablero: cómo va, por qué y para cuándo; el más nuevo primero.", true, s.listBoardUpdates)
	addCreate(srv, "post_board_update", "Publicar informe de un tablero", "Publica cómo va un tablero (en plazo, en riesgo…). No se edita ni se borra desde aquí. Pide org.project.create.", s.postBoardUpdate)
}

func (s *session) listBoardUpdates(ctx context.Context, in boardUpdatesInput) (string, error) {
	path, err := in.path()
	if err != nil {
		return "", err
	}
	var v struct {
		Data []struct {
			Status    string  `json:"status"`
			Body      string  `json:"body"`
			StartsOn  *string `json:"starts_on"`
			TargetOn  *string `json:"target_on"`
			Author    string  `json:"author"`
			CreatedAt string  `json:"created_at"`
		} `json:"data"`
		Truncated bool   `json:"truncated"`
		Next      string `json:"next_cursor"`
	}
	if err := s.get(ctx, withCursor(path+"/status-updates", in.Cursor), &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	switch {
	case len(v.Data) > 0:
	case in.Cursor != "":
		t.line("No hay informes anteriores.")
	default:
		t.line("Todavía no hay informes.")
	}
	for _, u := range v.Data {
		dates := ""
		if u.StartsOn != nil {
			dates += ", desde " + *u.StartsOn
		}
		if u.TargetOn != nil {
			dates += ", para " + *u.TargetOn
		}
		t.open()
		t.line("- %s (%s, %s%s)", t.inline(enClaro(u.Status), 20), t.inline(u.Author, 60), t.inline(u.CreatedAt, 40), t.inline(dates, 60))
		t.code(u.Body, 4000)
		t.close()
	}
	switch {
	case v.Next != "":
		t.moreAfter(v.Next)
	case v.Truncated:
		t.line("Hay más informes, anteriores: solo se pueden leer los %d más recientes.", len(v.Data))
	}
	return t.finish(), nil
}

func (s *session) postBoardUpdate(ctx context.Context, in boardUpdatePostInput) (string, error) {
	path, err := in.path()
	if err != nil {
		return "", err
	}
	body := map[string]any{"status": in.Status, "body": in.Body, "starts_on": in.StartsOn, "target_on": in.TargetOn}
	var out struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	if err := s.post(ctx, path+"/status-updates", body, &out); err != nil {
		return "", err
	}
	return "Publicado el informe " + out.ID + " del tablero." + boardNext(out.URL, "list_board_updates enseña los anteriores. No se borra desde aquí: si salió mal, publica otro que lo corrija."), nil
}
