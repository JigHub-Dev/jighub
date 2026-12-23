package mcpsrv

// followed_activity: lo que pasó en lo que la cuenta sigue y observa. Todo lo decide /api/v1.

import (
	"context"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type followedActivityInput struct {
	Source string `json:"source,omitempty" jsonschema:"followed: cuentas, organizaciones y temas que sigues; watched: proyectos que observas; vacío: todo"`
	Who    string `json:"who,omitempty" jsonschema:"solo lo de una cuenta que sigues, sin @"`
	Kind   string `json:"kind,omitempty" jsonschema:"person o agent: solo cambios de ese tipo de autor"`
	Type   string `json:"type,omitempty" jsonschema:"work, release, announcement, new_project, star o fact: solo esa clase"`
	Cursor string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

func registerFollowedActivity(srv *mcp.Server, s *session) {
	add(srv, "followed_activity", "Actividad de lo que sigues", "Lo que pasó en los últimos 60 días en lo que sigues (cuentas, organizaciones y temas) y en los proyectos que observas, versiones publicadas incluidas, lo más reciente primero. Solo lo que puedes leer.", true, s.followedActivity)
}

func (s *session) followedActivity(ctx context.Context, in followedActivityInput) (string, error) {
	q := url.Values{"limit": {"30"}}
	for k, v := range map[string]string{"source": in.Source, "who": in.Who, "kind": in.Kind, "type": in.Type, "cursor": in.Cursor} {
		if v != "" {
			q.Set(k, v)
		}
	}
	var list page[struct {
		Type     string   `json:"type"`
		At       string   `json:"at"`
		Project  string   `json:"project"`
		Task     string   `json:"task"`
		Motive   string   `json:"motive"`
		Changes  int      `json:"changes"`
		Reverted int      `json:"reverted"`
		Agents   []string `json:"agents"`
		Change   int64    `json:"change"`
		Topic    string   `json:"topic"`
		Title    string   `json:"title"`
		Number   int      `json:"number"`
		Actor    string   `json:"actor"`
		Stars    int      `json:"stars"`
		Tag      string   `json:"tag"`
	}]
	if err := s.get(ctx, "/api/v1/user/activity?"+q.Encode(), &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(list.Data) == 0 && list.Next == "" {
		t.line("Nada en los últimos 60 días de lo que sigues u observas.")
		return t.finish(), nil
	}
	t.open()
	for _, x := range list.Data {
		var what string
		switch x.Type {
		case "work":
			task := x.Task
			if task == "" {
				task = x.Motive
			}
			what = t.inline(task, 160) + " (" + strconv.Itoa(x.Changes) + " cambios, hasta @" + strconv.FormatInt(x.Change, 10) +
				", " + strconv.Itoa(x.Reverted) + " revertidos)"
		case "new_project":
			what = "proyecto nuevo"
			if x.Topic != "" {
				what += " del tema " + t.inline(x.Topic, 60)
			}
			if x.Actor != "" {
				what += ", creado por @" + t.inline(x.Actor, 60)
			}
		case "star":
			what = "@" + t.inline(x.Actor, 60) + " lo destacó"
		case "stars":
			what = "estrellas nuevas: " + strconv.Itoa(x.Stars)
		case "release":
			what = "versión " + t.inline(x.Tag, 80) + ": " + t.inline(x.Title, 160)
		case "announcement":
			what = "anuncio " + strconv.Itoa(x.Number) + ": " + t.inline(x.Title, 160)
		default:
			what = "@" + t.inline(x.Actor, 60) + " " + t.inline(x.Title, 160)
		}
		t.line("- %s %s: %s", t.inline(x.At, 40), t.inline(x.Project, 90), what)
	}
	t.close()
	if list.Next != "" {
		t.line("Hay más: cursor %s", list.Next)
	}
	return t.finish(), nil
}
