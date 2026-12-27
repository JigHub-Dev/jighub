package mcpsrv

// Pedir un pase para saltarse una congelación: la API de …/freezes/pass-requests. Aprobarlo es de una persona en la web.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type passRequestInput struct {
	textInput
	cursorInput
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Window   string `json:"window,omitempty" jsonschema:"para pedir un pase: el id de la ventana que dice list_freezes"`
	Reason   string `json:"reason,omitempty" jsonschema:"para qué lo necesitas; con window"`
	Withdraw string `json:"withdraw,omitempty" jsonschema:"el id de una petición propia, para retirarla"`
}

type passRequestOut struct {
	ID        string    `json:"id"`
	WindowID  string    `json:"window_id"`
	User      string    `json:"user"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
}

func registerPassRequests(srv *mcp.Server, s *session) {
	add(srv, "freeze_pass_request", "Pedir un pase", "Con window y reason pide un pase para saltarse una congelación (lo aprueba una persona en la web); con withdraw retira una petición propia; sin ninguno, enseña las que esperan.", false, s.passRequest)
}

func (s *session) passRequest(ctx context.Context, in passRequestInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	base += "/freezes"
	switch {
	case in.Withdraw != "" && in.Window != "":
		return "", errors.New("o window para pedir o withdraw para retirar, no los dos")
	case in.Withdraw != "":
		return s.dice("Petición retirada."), s.call(ctx, http.MethodDelete, base+"/pass-requests/"+url.PathEscape(in.Withdraw), nil, nil)
	case in.Window != "":
		var x passRequestOut
		if err := s.call(ctx, http.MethodPost, base+"/"+url.PathEscape(in.Window)+"/pass-requests", map[string]any{"reason": in.Reason}, &x); err != nil {
			return "", err
		}
		return s.dice("Pase pedido (") + x.ID + s.dice("). Lo decide una persona en la web; llega un aviso con la respuesta."), nil
	}
	var d page[passRequestOut]
	if err := s.get(ctx, withCursor(base+"/pass-requests?limit=100", in.Cursor), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("%s", s.dice("No hay pases pedidos sin decidir."))
		return t.finish(), nil
	}
	t.open()
	for _, x := range d.Data {
		t.line(s.dice("- %s · @%s · ventana %s · %s · %s"), x.ID, x.User, x.WindowID, x.CreatedAt.UTC().Format(time.RFC3339), t.inline(x.Reason, 500))
	}
	t.close()
	d.more(t)
	return t.finish(), nil
}
