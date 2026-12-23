package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// withdrawPage quita el título y la dirección de la carga guardada de un aviso de la wiki cuya página ya se borró, se ocultó o
// cambió de dirección, o con la wiki apagada.
func (s *Service) withdrawPage(ctx context.Context, d *store.WebhookDelivery) error {
	var env map[string]json.RawMessage
	var data map[string]any
	if d.ProjectID == nil || json.Unmarshal(d.Payload, &env) != nil || json.Unmarshal(env["data"], &data) != nil {
		return nil
	}
	slug, _ := data["slug"].(string)
	if slug == "" {
		return nil
	}
	project, err := s.q.ProjectByID(ctx, *d.ProjectID)
	if err != nil {
		return err
	}
	number, _ := data["page"].(float64)
	page, err := s.q.GetWikiPage(ctx, store.GetWikiPageParams{ProjectID: *d.ProjectID, Slug: slug})
	switch {
	case project.WikiOff: // apagada no se enseña ninguna
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return err
	case page.Number == int32(number):
		if _, err := s.q.GetConvHidden(ctx, &page.CommentID); errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
	}
	link, _ := data["url"].(string)
	data["url"] = strings.TrimSuffix(link, "/"+slug)
	delete(data, "slug")
	delete(data, "title")
	if env["data"], err = json.Marshal(data); err != nil {
		return err
	}
	d.Payload, err = json.Marshal(env)
	return err
}

// withdrawDiscussion quita el título de la carga guardada de un aviso de una discusión que ya se borró o se ocultó.
func (s *Service) withdrawDiscussion(ctx context.Context, d *store.WebhookDelivery) error {
	var env map[string]json.RawMessage
	var data map[string]any
	if d.ProjectID == nil || json.Unmarshal(d.Payload, &env) != nil || json.Unmarshal(env["data"], &data) != nil {
		return nil
	}
	number, _ := data["number"].(float64)
	if _, has := data["title"]; !has || number == 0 {
		return nil
	}
	got, err := s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: *d.ProjectID, Number: int32(number)})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return err
	case !got.Hidden:
		return nil
	}
	delete(data, "title")
	if env["data"], err = json.Marshal(data); err != nil {
		return err
	}
	d.Payload, err = json.Marshal(env)
	return err
}

// withdraw quita el texto de la carga guardada de un «comment.created» cuyo comentario ya se borró u ocultó, o se editó
// después. Todo lo que
// lee una entrega (envío, reintento, reenvío e historial) pasa por aquí.
func (s *Service) withdraw(ctx context.Context, d *store.WebhookDelivery) error {
	switch d.EventType {
	case WikiCreated, WikiEdited, WikiRestored:
		return s.withdrawPage(ctx, d)
	case DiscussionCreated, DiscussionAnswered, DiscussionUnanswered, DiscussionClosed, DiscussionReopened:
		return s.withdrawDiscussion(ctx, d)
	}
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
