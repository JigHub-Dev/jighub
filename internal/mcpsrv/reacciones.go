package mcpsrv

// Reaccionar a un issue, una propuesta, un cambio o una discusión, o a uno de sus comentarios. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type reactInput struct {
	Project    string `json:"project" jsonschema:"org/proyecto"`
	Emoji      string `json:"emoji" jsonschema:"+1, -1, risa, celebrar, confuso, corazon, cohete u ojos"`
	Issue      int    `json:"issue,omitempty" jsonschema:"número de issue"`
	Proposal   int    `json:"proposal,omitempty" jsonschema:"número de propuesta"`
	Change     uint64 `json:"change,omitempty" jsonschema:"número del cambio @N"`
	Discussion int    `json:"discussion,omitempty" jsonschema:"número de discusión"`
	CommentID  string `json:"comment_id,omitempty" jsonschema:"un comentario de esa conversación; sin él, la descripción"`
	Remove     bool   `json:"remove,omitempty" jsonschema:"true: quita tu reacción"`
}

func registerReactions(srv *mcp.Server, s *session) {
	add(srv, "react", "Reaccionar", "Pone o quita (remove) tu reacción en un issue, propuesta, @N, discusión o comentario. Versiones, react_release.", false, s.react)
}

func (s *session) react(ctx context.Context, in reactInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var paths []string
	if in.Issue > 0 {
		paths = append(paths, "/issues/"+strconv.Itoa(in.Issue))
	}
	if in.Proposal > 0 {
		paths = append(paths, "/proposals/"+strconv.Itoa(in.Proposal))
	}
	if in.Change > 0 {
		paths = append(paths, "/changes/"+strconv.FormatUint(in.Change, 10))
	}
	if in.Discussion > 0 {
		paths = append(paths, "/discussions/"+strconv.Itoa(in.Discussion))
	}
	if len(paths) != 1 {
		return "", errors.New("di solo uno: issue, proposal, change o discussion")
	}
	path := base + paths[0] + "/reactions"
	var got struct {
		Changed bool `json:"changed"`
	}
	done, same := "Reacción puesta.", "Ya tenías esa reacción."
	if in.Remove {
		done, same = "Reacción quitada.", "No tenías esa reacción."
		q := url.Values{"emoji": {in.Emoji}}
		if in.CommentID != "" {
			q.Set("comment_id", in.CommentID)
		}
		err = s.call(ctx, http.MethodDelete, path+"?"+q.Encode(), nil, &got)
	} else {
		body := map[string]any{"emoji": in.Emoji}
		if in.CommentID != "" {
			body["comment_id"] = in.CommentID
		}
		err = s.post(ctx, path, body, &got)
	}
	if err != nil {
		return "", err
	}
	if !got.Changed {
		return same, nil
	}
	return done, nil
}
