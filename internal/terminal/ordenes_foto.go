package terminal

// La foto de la cuenta del token.

import (
	"encoding/base64"
	"net/http"
)

const (
	rutaFoto = "/api/v1/user/avatar"
	// maxFoto es el tope de la foto en el servidor.
	maxFoto = 5 << 20
)

func ordenesFoto() []orden {
	const nota = " Pide el permiso de cambiar el perfil."
	return []orden{
		{ruta: "perfil foto", args: "<archivo>", n: 1, hacer: (*peticion).perfilFoto,
			ayuda: "Pone tu foto (JPG, PNG, WebP o GIF de hasta 5 MB); se recorta al centro en cuadrado." + nota},
		{ruta: "perfil foto-quitar", hacer: (*peticion).perfilFotoQuitar, ayuda: "Quita tu foto." + nota},
	}
}

func (p *peticion) perfilFoto() error {
	datos, _, err := leerParaSubir(p.args[0], maxFoto)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, rutaFoto, nil, map[string]string{"content_base64": base64.StdEncoding.EncodeToString(datos)},
		func(x struct {
			AvatarURL string `json:"avatar_url"`
		}) {
			p.di("Foto guardada: %s", linea(x.AvatarURL))
		})
}

func (p *peticion) perfilFotoQuitar() error {
	return hecho(p, http.MethodDelete, rutaFoto, nil, nil, func(struct{}) { p.di("Foto quitada.") })
}
