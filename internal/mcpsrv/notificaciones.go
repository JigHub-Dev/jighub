package mcpsrv

// Marcar y guardar avisos propios en MCP: el número es el que my_work escribe entre corchetes.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type markNotificationInput struct {
	ID string `json:"id,omitempty" jsonschema:"id del aviso o de la mención, el que sale entre corchetes en my_work"`
	// IDs marca varios de una vez con el mismo cambio.
	IDs   []string `json:"ids,omitempty" jsonschema:"en vez de id: hasta 100 avisos a la vez, con el mismo cambio; dice cuáles fallaron"`
	State string   `json:"state,omitempty" jsonschema:"hecha (por defecto), vista o nueva (no leído); no se manda junto con saved ni snooze"`
	Saved *bool    `json:"saved,omitempty" jsonschema:"true guarda el aviso para volver a él, false lo quita de guardados; sin state ni snooze"`
	// Snooze es el «posponer» de la web.
	Snooze *string `json:"snooze,omitempty" jsonschema:"pospone: 1h, manana, semana o una fecha RFC 3339; vacío lo despierta; sin state ni saved"`
	Mute   *bool   `json:"mute,omitempty" jsonschema:"true silencia la conversación y cierra el aviso; false quita el silencio; va solo"`
}

type markAllInput struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto: solo lo de ese; sin él, todo"`
	Type    string `json:"type,omitempty" jsonschema:"solo lo de ese tipo (los mismos valores que type en list_notifications, por ejemplo mencion, revision o propuesta); sin él, todos"`
	DryRun  bool   `json:"dry_run,omitempty" jsonschema:"solo decir cuántos cerraría, sin cerrar ninguno"`
}

func registerNotificationMark(srv *mcp.Server, s *session) {
	add(srv, "mark_notification", "Marcar un aviso", "Marca un aviso (o varios, ids) como hecho, visto o no leído, lo guarda, pospone o silencia (las menciones siguen). Pide user.notifications.", false, s.markNotification)
	add(srv, "mark_all_notifications", "Marcar todos los avisos como hechos", "Cierra de una vez tus avisos abiertos (con project, los de un proyecto; con type, los de un tipo). Lo guardado, lo pospuesto y los resúmenes se quedan. Pide user.notifications.", false, s.markAllNotifications)
}

func (s *session) markAllNotifications(ctx context.Context, in markAllInput) (string, error) {
	var out struct {
		Done   int  `json:"done"`
		DryRun bool `json:"dry_run"`
	}
	body := map[string]any{"project": in.Project, "type": in.Type}
	if in.DryRun {
		body["dry_run"] = true
	}
	if err := s.post(ctx, "/api/v1/user/notifications/done-all", body, &out); err != nil {
		return "", err
	}
	if out.DryRun {
		return s.dice("Simulacro: no se cerró ninguno. Se marcarían como hechos ") + strconv.Itoa(out.Done) + s.dice(" avisos."), nil
	}
	return s.dice("Avisos marcados como hechos: ") + strconv.Itoa(out.Done) + ".", nil
}

func (s *session) markNotification(ctx context.Context, in markNotificationInput) (string, error) {
	// Va dentro de la ruta: solo un número o un uuid.
	malo := func(id string) bool { return id == "" || strings.Trim(id, "0123456789abcdefABCDEF-") != "" }
	if len(in.IDs) > 0 && in.ID != "" {
		return "", errors.New("manda id o ids, no los dos")
	}
	if len(in.IDs) == 0 && malo(in.ID) {
		return "", errors.New("id es el número o el uuid que sale entre corchetes en my_work")
	}
	body := map[string]any{}
	if in.Saved != nil {
		body["saved"] = *in.Saved
	}
	if in.Snooze != nil {
		body["snooze"] = *in.Snooze
	}
	if in.Mute != nil {
		body["mute"] = *in.Mute
	}
	if len(body) == 0 && in.State == "" {
		in.State = "hecha"
	}
	if in.State != "" {
		body["state"] = in.State // con saved o snooze a la vez, la API lo rechaza
	}
	if len(in.IDs) > 0 {
		return s.markNotifications(ctx, in.IDs, body)
	}
	var out struct {
		State        string     `json:"state"`
		Saved        bool       `json:"saved"`
		SnoozedUntil *time.Time `json:"snoozed_until"`
	}
	id := in.ID
	if err := s.call(ctx, http.MethodPut, "/api/v1/user/notifications/"+id, body, &out); err != nil {
		return "", err
	}
	switch {
	case in.Mute != nil && *in.Mute:
		return s.dice("Aviso ") + id + s.dice(": silenciada su conversación; las menciones directas te siguen llegando."), nil
	case in.Mute != nil:
		return s.dice("Aviso ") + id + s.dice(": su conversación ya no está silenciada."), nil
	case in.Snooze != nil && out.SnoozedUntil != nil:
		return s.dice("Aviso ") + id + s.dice(": pospuesto hasta ") + out.SnoozedUntil.Format(time.RFC3339) + ".", nil
	case in.Snooze != nil && *in.Snooze != "":
		return s.dice("Aviso ") + id + s.dice(": no se pospuso; los hechos y los resúmenes no se posponen."), nil
	case in.Snooze != nil:
		return s.dice("Aviso ") + id + s.dice(": despierto."), nil
	case in.Saved == nil:
		return s.dice("Aviso ") + id + ": " + enClaro(out.State) + ".", nil
	case out.Saved:
		return s.dice("Aviso ") + id + s.dice(": guardado."), nil
	case *in.Saved:
		return s.dice("Aviso ") + id + s.dice(": no se guardó; los hechos y los resúmenes no se guardan."), nil
	}
	return s.dice("Aviso ") + id + s.dice(": quitado de guardados."), nil
}

// markNotifications es POST /user/notifications/bulk: el mismo cambio en varios.
func (s *session) markNotifications(ctx context.Context, ids []string, body map[string]any) (string, error) {
	body["ids"] = ids
	var out struct {
		Done []struct {
			ID string `json:"id"`
		} `json:"done"`
		Failed []struct {
			ID      string `json:"id"`
			Message string `json:"message"`
		} `json:"failed"`
	}
	if err := s.post(ctx, "/api/v1/user/notifications/bulk", body, &out); err != nil {
		return "", err
	}
	text := "Avisos cambiados: " + strconv.Itoa(len(out.Done)) + " de " + strconv.Itoa(len(out.Done)+len(out.Failed)) + "."
	for _, f := range out.Failed {
		text += "\nFalló " + oneLine(f.ID, 40) + ": " + oneLine(f.Message, 200)
	}
	if len(out.Failed) > 0 && len(out.Done) == 0 {
		return "", errors.New(text)
	}
	return text, nil
}
