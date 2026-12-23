package mcpsrv

import (
	"context"
	"errors"
)

type boardTrashInput struct {
	boardRef
	Action string `json:"action,omitempty" jsonschema:"list (por omisión) o restore"`
	ID     string `json:"id,omitempty" jsonschema:"restore: id de la entrada"`
}

type trashEntryInfo struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	RemovedBy string `json:"removed_by"`
	RemovedAt string `json:"removed_at"`
}

var trashKinds = map[string]string{
	"board_item": "tarjeta", "board_field": "campo", "board_option": "opción", "board_iteration": "iteración", "board_view": "vista",
	"label": "etiqueta", "milestone": "hito", "issue_filter": "filtro", "automation_rule": "regla", "recurring_issue": "issue repetido",
	"reply_template": "plantilla de respuesta", "discussion_category": "categoría", "package_version": "versión de paquete", "analysis_report": "informe de análisis", "release_attachment": "adjunto de versión", "release_draft": "borrador de versión", "issue_type": "tipo de issue", "org_property": "propiedad",
}

func (s *session) boardTrash(ctx context.Context, in boardTrashInput) (string, error) {
	path, err := in.path()
	if err != nil {
		return "", err
	}
	return s.removed(ctx, path, "La papelera del tablero está vacía.", in.Action, in.ID)
}

type projectTrashInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Action  string `json:"action,omitempty" jsonschema:"list (por omisión) o restore"`
	ID      string `json:"id,omitempty" jsonschema:"restore: id de la entrada"`
}

func (s *session) projectTrash(ctx context.Context, in projectTrashInput) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	return s.removed(ctx, path, "La papelera del proyecto está vacía.", in.Action, in.ID)
}

type orgTrashInput struct {
	Org    string `json:"org" jsonschema:"organización"`
	Action string `json:"action,omitempty" jsonschema:"list (por omisión) o restore"`
	ID     string `json:"id,omitempty" jsonschema:"restore: id de la entrada"`
}

func (s *session) orgTrash(ctx context.Context, in orgTrashInput) (string, error) {
	org, err := boardSeg(in.Org, "org")
	if err != nil {
		return "", err
	}
	return s.removed(ctx, "/api/v1/orgs/"+org, "La papelera de la organización está vacía.", in.Action, in.ID)
}

// removed lista o restaura la papelera que hay bajo path.
func (s *session) removed(ctx context.Context, path, empty, action, entry string) (string, error) {
	switch action {
	case "", "list":
		var list struct {
			Data      []trashEntryInfo `json:"data"`
			Truncated bool             `json:"truncated"`
		}
		if err := s.get(ctx, path+"/removed", &list); err != nil {
			return "", err
		}
		if len(list.Data) == 0 {
			return empty, nil
		}
		t := newText(ctx, textInput{})
		t.open()
		for _, e := range list.Data {
			t.line("%s · %s · %s · la quitó %s · %s", e.ID, trashKinds[e.Kind], t.inline(e.Name, 120), t.inline(e.RemovedBy, 60), e.RemovedAt)
		}
		t.close()
		if list.Truncated {
			t.line("Hay más: salen las %d más recientes (el tope). Las anteriores salen al restaurar o eliminar alguna de estas.", len(list.Data))
		}
		return t.finish(), nil
	case "restore":
		id, err := boardSeg(entry, "id")
		if err != nil {
			return "", err
		}
		var e trashEntryInfo
		if err := s.post(ctx, path+"/removed/"+id+"/restore", map[string]any{}, &e); err != nil {
			return "", err
		}
		t := newText(ctx, textInput{})
		t.line("Restaurado: %s %s.", trashKinds[e.Kind], t.inline(e.Name, 120))
		return t.finish(), nil
	}
	return "", errors.New("action es list o restore")
}
