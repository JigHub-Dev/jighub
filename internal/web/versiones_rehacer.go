package web

// Los archivos de versión que quedaron «pendientes» sin que nadie mire la versión (un reinicio a
// medias) se rehacen solos: de una en una y con pausa, para no competir por la memoria con quien está usando jighub.
// Mientras tanto no se sirven: una descarga solo entrega lo que está listo.

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/obs"
	"jighub/internal/rls"
)

const (
	rehacerPausa  = 10 * time.Second
	rehacerEspera = time.Minute // jig no contesta, el disco está lleno o el mantenimiento lo lleva otro proceso
)

// RebuildPendingReleases rehace las versiones publicadas con archivos pendientes, las más nuevas primero, y vuelve al acabar.
func (s *Server) RebuildPendingReleases(ctx context.Context) {
	defer obs.Rescue("web.RebuildPendingReleases")
	if s.rels == nil || s.jd == nil {
		return
	}
	all := rls.Maintenance(ctx, "rehacer los archivos de versión pendientes") // idioma: no (rls)
	rows, err := s.pool.Query(all, `SELECT r.project_id, r.tag FROM releases r
		WHERE r.state = 'published' AND EXISTS (SELECT 1 FROM release_assets a WHERE a.release_id = r.id AND a.state = 'pending')
		ORDER BY r.published_at DESC NULLS LAST, r.id`)
	if err != nil {
		slog.Warn("versiones: no se pudo ver qué archivos faltan", "error", err)
		return
	}
	type pending struct {
		ProjectV uuid.UUID `json:"-"`
		tag      string
	}
	var list []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.ProjectV, &p.tag); err != nil {
			rows.Close()
			slog.Warn("versiones: no se pudo ver qué archivos faltan", "error", err)
			return
		}
		list = append(list, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		slog.Warn("versiones: no se pudo ver qué archivos faltan", "error", err)
		return
	}
	for _, x := range list {
		// Antes de cada una: con jig caído fallaría y quedaría «falló», que ya no se reintenta solo.
		if !s.waitToRebuild(ctx) {
			return
		}
		p, err := s.q.GetProjectByID(all, x.ProjectV)
		if err != nil || p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
			continue
		}
		octx := rls.WithOrg(ctx, p.OrgID)
		rel, err := s.rels.Get(octx, p.ID, x.tag)
		if err != nil {
			continue
		}
		assets, err := s.rels.Assets(octx, rel.ID)
		if err != nil || !s.rels.Resume(p, rel, assets, s.relMtime(octx, p, rel.Tx)) {
			continue
		}
		for s.rels.Building(rel.ID) {
			if !pause(ctx, time.Second) {
				return
			}
		}
		if !pause(ctx, rehacerPausa) {
			return
		}
	}
}

// waitToRebuild espera a poder construir: jig contesta, hay disco y este proceso es el del mantenimiento. false: se apaga.
func (s *Server) waitToRebuild(ctx context.Context) bool {
	for {
		if ctx.Err() != nil {
			return false
		}
		if (s.leader == nil || s.leader()) && !authz.DiskFull() && s.jd.Call(ctx, "ping", nil, nil) == nil {
			return true
		}
		if !pause(ctx, rehacerEspera) {
			return false
		}
	}
}

// pause duerme d; false si ctx acabó antes.
func pause(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
