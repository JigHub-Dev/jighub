package web

import (
	"context"
	"log/slog"
	"time"

	"jighub/internal/apiusage"
	"jighub/internal/audit"
	"jighub/internal/backoff"
	"jighub/internal/idioma"
	"jighub/internal/obs"
	"jighub/internal/retencion"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// SetLeader dice cómo saber si a este proceso le toca el trabajo de fondo que no se puede repetir (durante una actualización hay
// dos sobre la misma base).
func (s *Server) SetLeader(es func() bool) { s.leader = es }

// Maintain corre las tareas periódicas de cuentas hasta que ctx termina: limpia sesiones y ceremonias vencidas, rota la
// clave de firma de los tokens cuando pasa su edad máxima y crea las particiones mensuales de la auditoría.
//
// Resiliencia: una pasada que falla (la base cayó, hubo un pánico) no mata el bucle ni espera una hora: se repite con retroceso
// exponencial (de 30 s a 10 min, con jitter) hasta que sale bien, y cada fallo queda en el registro (docs/OBSERVABILIDAD.md).
func (s *Server) Maintain(ctx context.Context) {
	// Apagando, lo que falte de la pasada lo hace quien releva: cada paso cortado diría «context canceled» y no es un fallo.
	fallo := func(msg string, err error) {
		if ctx.Err() == nil {
			slog.Error(msg, "error", err)
		}
	}
	tick := func() (ok bool) {
		defer func() {
			if r := recover(); r != nil {
				slog.Error("mantenimiento: pánico en la pasada; se reintenta", "error", r)
				ok = false
			}
		}()
		ok = true
		if err := s.pool.Ping(ctx); err != nil {
			slog.Warn("mantenimiento: la base no responde; se pospone la pasada", "error", err)
			return false
		}
		if err := s.auth.Purge(ctx); err != nil {
			ok = false
			fallo("mantenimiento: no se pudieron borrar las sesiones y ceremonias vencidas", err) // idioma: no
		}
		if _, err := s.q.PurgeDPoPProofs(ctx); err != nil {
			ok = false
			fallo("no se pudieron purgar las pruebas DPoP vencidas", err) // idioma: no
		}
		if _, err := apiusage.Purge(ctx, s.q, time.Now()); err != nil {
			ok = false
			fallo("mantenimiento: no se pudieron borrar las cifras de uso viejas", err) // idioma: no
		}
		if err := s.oauth.PruneDevices(ctx); err != nil {
			fallo("mantenimiento: códigos de dispositivo", err) // idioma: no
		}
		if err := s.oauth.PruneUnusedClients(ctx); err != nil {
			ok = false
			fallo("no se pudieron borrar los clientes OAuth sin uso", err) // idioma: no
		}
		if rotated, err := s.keys.RotateIfOld(ctx); err != nil {
			ok = false
			fallo("no se pudo rotar la clave de firma", err) // idioma: no
		} else if rotated {
			slog.Info("clave de firma de tokens rotada")
			s.audit.Log(ctx, audit.Event{Action: audit.SigningKeyRotated, ResourceKind: "signing_key", ActorKind: "system"})
		}
		s.syncVisibility(ctx)
		if n, err := s.checks.Sweep(ctx); err != nil {
			ok = false
			fallo("mantenimiento: no se pudo recortar el historial de checks", err) // idioma: no
		} else if n > 0 {
			slog.Info("historial de checks recortado", "filas", n)
		}
		if _, err := s.followDigests(ctx, time.Now()); err != nil {
			ok = false
			fallo("no se pudo dejar el resumen semanal de seguidos", err) // idioma: no
		}
		if _, err := s.dailyDigests(ctx, time.Now()); err != nil {
			ok = false
			fallo("no se pudo dejar el resumen del día", err) // idioma: no
		}
		if n, err := s.conv.ResumeFollowNotices(ctx); err != nil {
			ok = false
			fallo("no se pudieron terminar los avisos a quienes siguen", err) // idioma: no
		} else if n > 0 {
			slog.Info("avisos a quienes siguen terminados", "comentarios", n)
		}
		if n, err := s.billing.RenewDue(ctx); err != nil {
			ok = false
			fallo("no se pudieron renovar las suscripciones", err) // idioma: no
		} else if n > 0 {
			slog.Info("suscripciones renovadas", "organizaciones", n)
		}
		if _, err := s.billing.RevokeUnpaid(ctx); err != nil {
			ok = false
			fallo("no se pudieron retirar los planes de pago sin cobro", err) // idioma: no
		}
		if err := audit.EnsurePartitions(ctx, s.q, time.Now()); err != nil {
			ok = false
			fallo("no se pudieron crear las particiones de auditoría", err) // idioma: no
		}
		if months, err := retencion.PurgarAuditoria(ctx, s.pool, time.Now()); err != nil {
			ok = false
			fallo("no se pudo borrar la auditoría vencida", err) // idioma: no
		} else if len(months) > 0 {
			slog.Info("auditoría vencida borrada", "meses", months)
		}
		if n, err := retencion.PurgarAntiguosMiembros(ctx, s.pool, time.Now()); err != nil {
			ok = false
			fallo("no se pudieron borrar los antiguos miembros vencidos", err) // idioma: no
		} else if n > 0 {
			slog.Info("antiguos miembros vencidos borrados", "filas", n)
		}
		return ok
	}
	closing := make(chan struct{})
	go s.compareWithJig(ctx)
	go func() { defer close(closing); s.retryCloses(ctx) }()
	defer func() {
		if ctx.Err() != nil {
			<-closing
		}
	}()
	failures := 0
	for {
		next := time.Hour
		if ctx.Err() != nil {
			return
		}
		if s.leader != nil && !s.leader() {
			if !backoff.Sleep(ctx, time.Second) {
				return
			}
			continue
		}
		ok := tick()
		if ctx.Err() != nil {
			return
		}
		if ok {
			if failures > 0 {
				slog.Info("mantenimiento: la pasada volvió a salir bien", "fallos_seguidos", failures)
			}
			failures = 0
		} else {
			obs.BackgroundErrors.Inc("mantenimiento")
			next = backoff.Delay(failures, maintainRetryMin, maintainRetryMax)
			failures++
			slog.Warn("mantenimiento: la pasada falló; se reintenta", "en", next.Round(time.Second).String(), "fallos_seguidos", failures)
		}
		if !backoff.Sleep(ctx, next) {
			return
		}
	}
}

// Espera entre reintentos de una pasada de mantenimiento fallida: 30 s, 1 min, 2 min… hasta 10 min.
const (
	maintainRetryMin = 30 * time.Second
	maintainRetryMax = 10 * time.Minute
)

func init() {
	vbase.AuditLabels[audit.RetentionChanged] = textos.ProyectoVariosAudRetencion.En(idioma.ES)
}
