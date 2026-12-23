package mcpsrv

// list_deleted_comments: la papelera de comentarios de un proyecto (GET …/trash, lo mismo que «jh papelera»). Solo se mira:
// la API no devuelve el texto ni restaura, y eliminar para siempre va solo por la web.

import (
	"context"
	"net/url"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type deletedCommentsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	cursorInput
	textInput
}

func registerDeletedComments(srv *mcp.Server, s *session) {
	add(srv, "list_deleted_comments", "Comentarios borrados sin eliminar", "Comentarios borrados aún sin eliminar: dónde estaban, quién y cuándo se eliminan; sin el texto y no se restauran. Pide project.settings. Lo demás que quitan agentes, project_trash.", true, s.listDeletedComments)
}

// trashSubjects dice en español cada tipo de conversación; lo que no esté sale como lo da la API.
var trashSubjects = map[string]string{"land": "cambio @", "issue": "issue #", "proposal": "propuesta ", "discussion": "discusión "}

func (s *session) listDeletedComments(ctx context.Context, in deletedCommentsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d page[struct {
		ID        string     `json:"id"`
		Subject   string     `json:"subject_kind"`
		Key       string     `json:"subject_key"`
		DeletedBy string     `json:"deleted_by"`
		DeletedAt time.Time  `json:"deleted_at"`
		PurgeAt   *time.Time `json:"purge_at"`
	}]
	if err := s.get(ctx, withCursor(base+"/trash?"+url.Values{"limit": {"30"}}.Encode(), in.Cursor), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("No hay comentarios borrados sin eliminar.")
		return t.finish(), nil
	}
	t.open()
	for _, x := range d.Data {
		where, known := trashSubjects[x.Subject]
		if !known {
			where = t.inline(x.Subject, 40) + " "
		}
		purge := ""
		if x.PurgeAt != nil {
			purge = " · se elimina desde el " + x.PurgeAt.Format(time.DateOnly)
		}
		t.line("- %s%s · lo borró %s el %s%s · %s", where, t.inline(x.Key, 120), t.inline(x.DeletedBy, 80), x.DeletedAt.Format(time.DateOnly), purge, x.ID)
	}
	t.close()
	t.moreAfter(d.Next)
	return t.finish(), nil
}
