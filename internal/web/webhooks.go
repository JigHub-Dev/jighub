package web

import (
	"context"

	"jighub/internal/hechos"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// wireWebhooks crea el servicio de webhooks y lo conecta con la conversación (issues, comentarios, propuestas).
func (s *Server) wireWebhooks(master []byte) {
	s.hooks = webhooks.New(s.q, webhooks.Config{MasterKey: master, BaseURL: s.cfg.BaseURL, AllowPrivate: s.privateHooks(),
		PerHostPerMinute: s.cfg.WebhooksPerHostPerMinute, PerOwnerPerDay: s.cfg.WebhooksPerDay})
	s.hooks.Counts = s.dailyFigures // parte_diario.go
	s.bridge = webhooks.Bridge{S: s.hooks, Conv: s.conv, Labels: s.labels, Paths: s.changedPaths}
	if s.com != nil { // antes de SetHook: el gancho se queda con una copia
		s.bridge.Newcomers = s.com
		s.bridge.Greet = s.greet
	}
	s.hooks.OnPaused = s.bridge.WebhookPaused
	s.conv.SetHook(s.bridge.Hook)
	hechos.AlSalir(s.bridge.Fact)
	if s.freeze != nil { // wireFreeze va antes
		s.freeze.OnChange = s.bridge.FreezeChanged
		s.freeze.OnPass = s.bridge.FreezePass
	}
	if s.com != nil {
		s.com.OnLimit = s.bridge.InteractionLimit
		s.com.OnOrgLimit = s.bridge.OrgInteractionLimit
	}
}

// hookReleases engancha la publicación de versiones, los troncos y los marcadores con los webhooks (la web crea esos
// servicios después).
func (s *Server) hookReleases() {
	if s.trunks != nil {
		s.trunks.OnChange = s.bridge.TrunkChanged
	}
	if s.rels != nil {
		s.rels.OnPublish = s.releasePublished
		s.rels.OnWithdraw = s.bridge.ReleaseWithdrawn
		s.rels.OnEdit = s.bridge.ReleaseEdited
	}
}

// Webhooks devuelve el servicio de webhooks (main le conecta la cola de trabajos).
func (s *Server) Webhooks() *webhooks.Service { return s.hooks }

// privateHooks dice si los webhooks pueden apuntar a http y a redes privadas.
func (s *Server) privateHooks() bool { return s.cfg.WebhooksAllowPrivate || s.cfg.Dev }

// changedPaths son los archivos de un @N de principal, para el filtro por ruta de los webhooks. Sale de jig y no del índice
// de rutas, que puede ir por detrás del aviso.
func (s *Server) changedPaths(ctx context.Context, p store.Project, tx uint64) ([]string, error) {
	show, err := s.jd.Show(ctx, p.JigdProject, tx)
	if err != nil {
		return nil, err
	}
	changes, err := s.jd.AllChanges(ctx, p.JigdProject, show)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(changes))
	for i, c := range changes {
		out[i] = c.Path
	}
	return out, nil
}
