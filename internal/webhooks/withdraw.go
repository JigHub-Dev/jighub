package webhooks

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// withdraw quita el texto de la carga guardada de un «comment.created» cuyo comentario ya se borró u ocultó, o se editó
// después. Todo lo que
// lee una entrega (envío, reintento, reenvío e historial) pasa por aquí.
func (s *Service) withdraw(ctx context.Context, d *store.WebhookDelivery) error {
	if d.EventType != CommentCreated {
		return nil
	}
	var env map[string]json.RawMessage
	var data map[string]any
	if json.Unmarshal(d.Payload, &env) != nil || json.Unmarshal(env["data"], &data) != nil {
		return nil
	}
	raw, _ := data["comment_id"].(string)
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil
	}
	published, err := s.q.CommentTextPublished(ctx, store.CommentTextPublishedParams{ID: id, Since: d.CreatedAt})
	if err != nil || published {
		return err
	}
	delete(data, "body")
	if env["data"], err = json.Marshal(data); err != nil {
		return err
	}
	d.Payload, err = json.Marshal(env)
	return err
}
