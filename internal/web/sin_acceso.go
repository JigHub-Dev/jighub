package web

import (
	"context"
	"strings"

	"jighub/internal/config"
)

// Lo que puede hacer por su cuenta quien se quedó sin forma de entrar: en la nube no hay quien corra `jighub admin` por esa
// persona desde su lado, así que se le ofrece el correo y el contacto de la instalación.
type selfServiceHelp struct {
	cloud, mail bool
	contact     string // JIGHUB_ABUSE_CONTACT: correo o dirección; puede estar vacío
}

type keySelfService struct{}

func (s *Server) selfServiceHelp() selfServiceHelp {
	return selfServiceHelp{cloud: s.cfg.Mode == config.ModeCloud, mail: s.accessMail != nil, contact: s.cfg.AbuseContact}
}

func withSelfService(ctx context.Context, h selfServiceHelp) context.Context {
	return context.WithValue(ctx, keySelfService{}, h)
}

func selfService(ctx context.Context) selfServiceHelp {
	h, _ := ctx.Value(keySelfService{}).(selfServiceHelp)
	return h
}

// contactHref es el enlace de un contacto, o vacío si no es ni un correo ni una dirección web.
func contactHref(contact string) string {
	switch {
	case strings.HasPrefix(contact, "https://"), strings.HasPrefix(contact, "mailto:"):
		return contact
	case strings.Contains(contact, "@") && !strings.ContainsAny(contact, " :/"):
		return "mailto:" + contact
	}
	return ""
}
