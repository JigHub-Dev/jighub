package vbase

import (
	"context"
	"strings"
)

// Lo que puede hacer por su cuenta quien se quedó sin forma de entrar: en la nube no hay quien corra `jighub admin` por esa
// persona desde su lado, así que se le ofrece el correo y el contacto de la instalación.
type SelfServiceHelp struct {
	Cloud, Mail bool   `json:"-"`
	Contact     string `json:"-"` // JIGHUB_ABUSE_CONTACT: correo o dirección; puede estar vacío
}

type KeySelfService struct{}

func SelfService(ctx context.Context) SelfServiceHelp {
	h, _ := ctx.Value(KeySelfService{}).(SelfServiceHelp)
	return h
}

// contactHref es el enlace de un contacto, o vacío si no es ni un correo ni una dirección web.
func ContactHref(contact string) string {
	switch {
	case strings.HasPrefix(contact, "https://"), strings.HasPrefix(contact, "mailto:"):
		return contact
	case strings.Contains(contact, "@") && !strings.ContainsAny(contact, " :/"):
		return "mailto:" + contact
	}
	return ""
}
