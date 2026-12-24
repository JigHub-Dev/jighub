package ui

import "context"

type fotosKey struct{}

type fotosOrgKey struct{}

// ConFotosOrg da a las plantillas la huella de la imagen de cada organización, por su slug.
func ConFotosOrg(ctx context.Context, f func(slug string) string) context.Context {
	return context.WithValue(ctx, fotosOrgKey{}, f)
}

// fotoOrg da la dirección de la imagen de una organización, o "" sin ella.
func fotoOrg(ctx context.Context, slug string) string {
	f, ok := ctx.Value(fotosOrgKey{}).(func(string) string)
	if !ok || slug == "" {
		return ""
	}
	if hash := f(slug); hash != "" {
		return "/orgs/" + slug + "/imagen?v=" + hash
	}
	return ""
}

// Foto es la foto de una cuenta: su huella (de ella sale la dirección) y si la cuenta es de un agente.
type Foto struct {
	Hash   string
	Agente bool
}

// ConFotos da a las plantillas la forma de saber qué cuentas tienen foto. Sin esto, todos los avatares llevan iniciales.
func ConFotos(ctx context.Context, f func(cuenta string) Foto) context.Context {
	return context.WithValue(ctx, fotosKey{}, f)
}

var si = true

// esAgente pide que la foto sea de una cuenta de agente.
var esAgente = &si

// FotoURL es la dirección de una foto; grande para el perfil, pequeña para todo lo demás.
func FotoURL(hash string, grande bool) string {
	if hash == "" {
		return ""
	}
	if grande {
		return "/avatar/" + hash
	}
	return "/avatar/" + hash + "/p"
}

// foto da la dirección de la foto pequeña de una cuenta, o "". Con agente distinto de nil, la cuenta tiene que ser de ese tipo.
func foto(ctx context.Context, cuenta string, agente *bool) string {
	f, ok := ctx.Value(fotosKey{}).(func(string) Foto)
	if !ok || cuenta == "" {
		return ""
	}
	x := f(cuenta)
	if agente != nil && x.Agente != *agente {
		return ""
	}
	return FotoURL(x.Hash, false)
}

// FotoDe es la dirección de la foto pequeña de una cuenta de ese tipo, o "" (lo que se manda a las islas en JSON).
func FotoDe(ctx context.Context, cuenta string, agente bool) string {
	return foto(ctx, cuenta, &agente)
}
