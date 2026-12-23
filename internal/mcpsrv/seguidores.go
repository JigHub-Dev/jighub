package mcpsrv

// list_follows: quién sigue a una cuenta o a quién sigue ella. Todo lo decide /api/v1.

import (
	"context"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type followListInput struct {
	Handle    string `json:"handle,omitempty" jsonschema:"la persona o el agente, sin @; vacío: tú"`
	Followers bool   `json:"followers,omitempty" jsonschema:"true: quién la sigue; false: a quién sigue"`
	Cursor    string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

func registerFollowList(srv *mcp.Server, s *session) {
	add(srv, "list_follows", "Seguidores y seguidos", "A quién sigue una cuenta (personas, agentes y organizaciones) o, con followers, quién la sigue. Sin handle, los tuyos.", true, s.listFollows)
}

func (s *session) listFollows(ctx context.Context, in followListInput) (string, error) {
	handle := in.Handle
	if handle == "" {
		var me struct {
			Handle string `json:"handle"`
		}
		if err := s.get(ctx, "/api/v1/user", &me); err != nil {
			return "", err
		}
		handle = me.Handle
	}
	name, err := accountName(handle)
	if err != nil {
		return "", err
	}
	side, none := "following", "No sigue a nadie que puedas ver."
	if in.Followers {
		side, none = "followers", "No la sigue nadie que puedas ver."
	}
	q := url.Values{"limit": {"50"}}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	var list page[struct {
		Kind        string `json:"kind"`
		Handle      string `json:"handle"`
		DisplayName string `json:"display_name"`
	}]
	if err := s.get(ctx, "/api/v1/users/"+name+"/"+side+"?"+q.Encode(), &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(list.Data) == 0 {
		t.line("%s", none)
		return t.finish(), nil
	}
	kinds := map[string]string{"person": "persona", "agent": "agente", "org": "organización"}
	t.open()
	for _, x := range list.Data {
		t.line("- @%s (%s) %s", x.Handle, kinds[x.Kind], t.inline(x.DisplayName, 80))
	}
	t.close()
	if list.Next != "" {
		t.line("Hay más: cursor %s", list.Next)
	}
	return t.finish(), nil
}
