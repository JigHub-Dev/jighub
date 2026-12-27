package api

import (
	"strings"
	"testing"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// «jh que-puedo» en inglés contestaba en español a un agente: el motivo se arma con varias frases y faltaban en el catálogo.
func TestElMotivoDeQuePuedoSaleEnInglés(t *testing.T) {
	for _, es := range []string{
		"Un token no gana permisos después de creado: quien responde por ti crea otro con ese permiso en https://x/ajustes/agentes (pídeselo; en MCP, ask_question; en jh, preguntar). Además, a tu cuenta le falta el rol «Mantenedor» o más: lo cambia quien es dueño del proyecto.",
		"Hace falta el rol «Mantenedor» o más.",
	} {
		en, ok := textos.MensajeAPI(idioma.EN, 200, es)
		if !ok || strings.ContainsAny(en, "áéíóúñ") || strings.Contains(en, "preguntar)") && strings.Contains(en, "en jh") || strings.Contains(en, "Mantenedor") {
			t.Errorf("sin inglés: %q -> %q", es, en)
		}
	}
}
