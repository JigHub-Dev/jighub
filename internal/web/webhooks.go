package web

import (
	"jighub/internal/webhooks"
)

// wireWebhooks crea el servicio de webhooks y lo conecta con la conversación (issues, comentarios, propuestas).
func (s *Server) wireWebhooks(master []byte) {
	s.hooks = webhooks.New(s.q, webhooks.Config{MasterKey: master, BaseURL: s.cfg.BaseURL, AllowPrivate: s.privateHooks(),
		PerHostPerMinute: s.cfg.WebhooksPerHostPerMinute, PerOwnerPerDay: s.cfg.WebhooksPerDay})
	s.bridge = webhooks.Bridge{S: s.hooks, Conv: s.conv, Labels: s.labels}
	s.conv.SetHook(s.bridge.Hook)
}

// hookReleases engancha la publicación de versiones con los webhooks (la web crea el servicio de versiones después).
func (s *Server) hookReleases() {
	if s.rels != nil {
		s.rels.OnPublish = s.bridge.ReleasePublished
	}
}

// Webhooks devuelve el servicio de webhooks (main le conecta la cola de trabajos).
func (s *Server) Webhooks() *webhooks.Service { return s.hooks }

// privateHooks dice si los webhooks pueden apuntar a http y a redes privadas.
func (s *Server) privateHooks() bool { return s.cfg.WebhooksAllowPrivate || s.cfg.Dev }
