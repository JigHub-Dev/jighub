package mcpsrv

// Ofrecerse a ayudar en un proyecto que busca ayuda, desde MCP. Todo lo decide /api/v1; nada de esto da permisos ni roles.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enclaro"
)

type offerHelpInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Text     string `json:"text,omitempty" jsonschema:"en qué quieres ayudar, hasta 500 caracteres"`
	Area     string `json:"area,omitempty" jsonschema:"área, opcional"`
	Issue    int    `json:"issue,omitempty" jsonschema:"número de la tarea, opcional"`
	Withdraw bool   `json:"withdraw,omitempty" jsonschema:"true: retiras el que está abierto"`
	textInput
}

type listHelpOffersInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
}

type answerHelpOfferInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	ID       string `json:"id" jsonschema:"el id que da list_help_offers"`
	Reply    string `json:"reply,omitempty" jsonschema:"la respuesta, hasta 500 caracteres"`
	Decision string `json:"decision,omitempty" jsonschema:"aceptar o rechazar; solo una persona. Sin ella solo se contesta"`
	textInput
}

type helpWantedInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Wanted  bool   `json:"wanted" jsonschema:"true: el proyecto busca ayuda"`
}

type helpOfferView struct {
	ID          string    `json:"id"`
	By          string    `json:"by"`
	Responsible string    `json:"responsible"`
	Area        string    `json:"area"`
	Issue       int       `json:"issue"`
	Text        string    `json:"text"`
	Status      string    `json:"status"`
	Reply       string    `json:"reply"`
	RepliedBy   string    `json:"replied_by"`
	CreatedAt   time.Time `json:"created_at"`
	Hidden      bool      `json:"hidden"`
}

func registerHelpOffers(srv *mcp.Server, s *session) {
	add(srv, "offer_help", "Ofrecerse a ayudar", "Te ofreces a ayudar en un proyecto que marcó que busca ayuda, o retiras tu ofrecimiento con withdraw. No da permisos. Uno abierto por persona (con sus agentes) y proyecto. Solo si te lo pidieron.", false, s.offerHelp)
	add(srv, "list_help_offers", "Ofrecimientos de ayuda", "Si el proyecto busca ayuda, tu ofrecimiento y, si lo mantienes, la lista entera.", true, s.listHelpOffers)
	add(srv, "answer_help_offer", "Contestar un ofrecimiento de ayuda", "Quien mantiene contesta un ofrecimiento. Aceptar o rechazar lo hace una persona, no un agente. Aceptar no da acceso: se invita aparte.", false, s.answerHelpOffer)
	add(srv, "set_help_wanted", "Marcar que se busca ayuda", "Enciende o apaga en un proyecto que busca ayuda. Mientras está apagado nadie puede ofrecerse.", false, s.setHelpWanted)
}

func helpOfferLines(t *text, o helpOfferView) {
	by := "@" + o.By
	if o.Responsible != "" {
		by += " (agente, responde @" + o.Responsible + ")"
	}
	t.line("- %s · %s · %s · %s", o.ID, by, enclaro.F(o.Status), o.CreatedAt.UTC().Format("2006-01-02"))
	if o.Area != "" {
		t.line("  área: %s", t.inline(o.Area, 80))
	}
	if o.Issue > 0 {
		t.line("  tarea #%d", o.Issue)
	}
	t.line("  %s", t.inline(o.Text, 500))
	if o.Hidden {
		t.line("  oculto por quien modera (mira my_moderation)")
	}
	if o.Reply != "" {
		t.line("  respuesta de @%s: %s", o.RepliedBy, t.inline(o.Reply, 500))
	}
}

func (s *session) offerHelp(ctx context.Context, in offerHelpInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Withdraw {
		if err := s.call(ctx, http.MethodDelete, base+"/help-offers", nil, nil); err != nil {
			return "", err
		}
		return s.dice("Ofrecimiento retirado."), nil
	}
	if strings.TrimSpace(in.Text) == "" {
		return "", errors.New("«text» cuenta en qué quieres ayudar")
	}
	body := map[string]any{"text": in.Text}
	if in.Area != "" {
		body["area"] = in.Area
	}
	if in.Issue > 0 {
		body["issue"] = in.Issue
	}
	var o helpOfferView
	if err := s.call(ctx, http.MethodPost, base+"/help-offers", body, &o); err != nil {
		return "", err
	}
	return s.dice("Enviado a quien mantiene. No tienes ningún permiso nuevo; la respuesta se ve con list_help_offers.") + s.deshacer(s.dice("offer_help con withdraw=true lo retira")), nil
}

func (s *session) listHelpOffers(ctx context.Context, in listHelpOffersInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var v struct {
		Wanted bool            `json:"wanted"`
		Mine   *helpOfferView  `json:"mine"`
		Offers []helpOfferView `json:"offers"`
	}
	if err := s.get(ctx, base+"/help-offers", &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if v.Wanted {
		t.line("Este proyecto busca ayuda.")
	} else {
		t.line("Este proyecto no ha marcado que busca ayuda.")
	}
	if v.Mine != nil || len(v.Offers) > 0 {
		t.open()
		if v.Mine != nil {
			t.line("Tu ofrecimiento:")
			helpOfferLines(t, *v.Mine)
		}
		if len(v.Offers) > 0 {
			t.line("Ofrecimientos: %s", strconv.Itoa(len(v.Offers)))
			for _, o := range v.Offers {
				helpOfferLines(t, o)
			}
		}
		t.close()
	}
	return t.finish(), nil
}

func (s *session) answerHelpOffer(ctx context.Context, in answerHelpOfferInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(in.ID)
	if id == "" || strings.ContainsAny(id, "/?#%.") {
		return "", errors.New("«id» es el que da list_help_offers")
	}
	path := base + "/help-offers/" + url.PathEscape(id)
	body := map[string]any{"text": in.Reply}
	if in.Decision != "" {
		path += "/decision"
		body["decision"] = in.Decision
	} else {
		if strings.TrimSpace(in.Reply) == "" {
			return "", errors.New("manda «reply», «decision» o las dos")
		}
		path += "/reply"
	}
	if err := s.call(ctx, http.MethodPost, path, body, nil); err != nil {
		return "", err
	}
	if in.Decision == "aceptar" {
		return s.dice("Aceptado. No le da acceso: si lo necesita, una persona lo invita desde los ajustes de acceso del proyecto."), nil
	}
	return s.dice("Guardado."), nil
}

func (s *session) setHelpWanted(ctx context.Context, in helpWantedInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodPut, base+"/help-wanted", map[string]any{"wanted": in.Wanted}, nil); err != nil {
		return "", err
	}
	if in.Wanted {
		return s.dice("El proyecto busca ayuda."), nil
	}
	return s.dice("El proyecto ya no busca ayuda."), nil
}
