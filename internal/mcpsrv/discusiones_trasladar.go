package mcpsrv

import (
	"context"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type transferDiscussionInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto de origen"`
	Number   int    `json:"number" jsonschema:"número de la discusión"`
	To       string `json:"to" jsonschema:"proyecto de destino, de la misma organización (solo su nombre corto)"`
	Category string `json:"category,omitempty" jsonschema:"slug de la categoría en el destino; vacío: la equivalente"`
	Publish  bool   `json:"confirm_visibility,omitempty" jsonschema:"true si el destino lo lee más gente que el origen y quien te lo pide lo aceptó"`
}

func registerTransferDiscussion(srv *mcp.Server, s *session) {
	add(srv, "transfer_discussion", "Trasladar una discusión", "Lleva una discusión a otro proyecto de la organización. No se deshace: solo si te lo pidieron. Pide project.settings en los dos.", false, s.transferDiscussion)
}

func (s *session) transferDiscussion(ctx context.Context, in transferDiscussionInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
		Org             string   `json:"org"`
		Project         string   `json:"project"`
		Number          int      `json:"number"`
		URL             string   `json:"url"`
		CarriedComments int      `json:"carried_comments"`
		LostLabels      []string `json:"lost_labels"`
		AnswerLost      bool     `json:"answer_lost"`
	}
	body := map[string]any{"project": in.To, "category": in.Category, "confirm_visibility": in.Publish}
	if err := s.post(ctx, base+"/discussions/"+strconv.Itoa(in.Number)+"/transfer", body, &out); err != nil {
		return "", err
	}
	msg := "Trasladada a " + out.Org + "/" + out.Project + " como la discusión " + strconv.Itoa(out.Number) + " (" + strconv.Itoa(out.CarriedComments) + " respuestas). " + out.URL
	if len(out.LostLabels) > 0 {
		msg += " El destino no tiene estas etiquetas: " + strings.Join(out.LostLabels, ", ") + "."
	}
	if out.AnswerLost {
		msg += " La respuesta marcada estaba oculta o borrada y no pasó."
	}
	return msg, nil
}
