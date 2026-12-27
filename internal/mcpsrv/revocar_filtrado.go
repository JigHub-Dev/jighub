package mcpsrv

// Anular un secreto de jighub que se quedó a la vista (POST /api/v1/credentials/revoke). Ninguna respuesta dice de quién era ni
// si valía.

import (
	"context"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type revokeLeakedInput struct {
	Token string `json:"token" jsonschema:"el secreto de jighub hallado a la vista, entero (jh_pat_, jh_agt_, jh_oat_, jh_ort_, jh_scim_, jh_ocs_ o jh_inv_)"`
}

type exposedSecretInput struct {
	ID string `json:"id" jsonschema:"el id del hallazgo, de my_exposed_tokens"`
}

type noExposedInput struct{}

func registerLeakedTokenRevoke(srv *mcp.Server, s *session) {
	add(srv, "my_exposed_tokens", "Secretos tuyos a la vista", "Credenciales que todavía valen y cuyo secreto jighub vio escrito (código, issues o comentarios): las tuyas, las de tus agentes y las de las organizaciones que posees. No devuelve ningún secreto. Una persona necesita account.sessions.", true, s.exposedTokens)
	add(srv, "revoke_exposed_token", "Anular una credencial a la vista", "Anula la credencial de un hallazgo de my_exposed_tokens. Deja de valer al instante y no se deshace: lo que la usara deja de funcionar.", false, s.revokeExposedToken)
	add(srv, "revoke_leaked_token", "Anular un token filtrado", "Anula un token, secreto o enlace de jighub que encontraste a la vista (en código, un issue, un registro), presentándolo; no hace falta que sea tuyo. No dice de quién es ni si valía, y quien responde por él recibe el aviso. Deja de valer al instante y no se deshace: úsala solo con secretos filtrados.", false, s.revokeLeakedToken)
}

func (s *session) revokeLeakedToken(ctx context.Context, in revokeLeakedInput) (string, error) {
	var out struct {
		Message string `json:"message"`
	}
	if err := s.post(ctx, "/api/v1/credentials/revoke", map[string]any{"token": in.Token}, &out); err != nil {
		return "", err
	}
	t := &text{}
	t.line("%s", t.inline(out.Message, 300))
	return t.finish(), nil
}

func (s *session) exposedTokens(ctx context.Context, _ noExposedInput) (string, error) {
	var out struct {
		Exposed []struct {
			ID, Kind, Name, Account, Where string
		} `json:"exposed"`
		Truncated bool `json:"truncated"`
	}
	if err := s.get(ctx, "/api/v1/user/leaked-tokens", &out); err != nil {
		return "", err
	}
	t := &text{}
	if len(out.Exposed) == 0 {
		t.line("No hay ningún secreto tuyo a la vista.")
	}
	for _, x := range out.Exposed {
		t.line("- id %s: %s «%s» %s, en %s", t.inline(x.ID, 40), t.inline(x.Kind, 30), t.inline(x.Name, 80), t.inline(x.Account, 40), t.inline(x.Where, 200))
	}
	if out.Truncated {
		t.line("Hay más: al anular estos salen los demás.")
	}
	return t.finish(), nil
}

func (s *session) revokeExposedToken(ctx context.Context, in exposedSecretInput) (string, error) {
	if err := s.post(ctx, "/api/v1/user/leaked-tokens/"+url.PathEscape(strings.TrimSpace(in.ID))+"/revoke", nil, nil); err != nil {
		return "", err
	}
	return s.dice("Anulada: ese secreto ya no vale."), nil
}
