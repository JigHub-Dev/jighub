package deps

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// subject es el asunto de los avisos a quien mantiene: uno solo por proyecto.
const subject = "dependencias"

// Dismiss descarta un aviso con su motivo y lo deja en la auditoría. Quien llama comprueba que by mantiene el proyecto.
func (s *Service) Dismiss(ctx context.Context, p store.Project, id uuid.UUID, by authz.Actor, reason, ip string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" || utf8.RuneCountInString(reason) > MaxReason || !utf8.ValidString(reason) || strings.ContainsRune(reason, 0) {
		return ErrReason
	}
	return s.triage(ctx, p, id, by, ip, audit.DependencyDismissed, map[string]any{"motivo": reason}, func(q *store.Queries) (int64, error) {
		return q.DismissDepsAlert(ctx, store.DismissDepsAlertParams{DismissedBy: &by.ID, DismissReason: reason, ProjectID: p.ID, ID: id})
	})
}

// Reopen deshace un descarte.
func (s *Service) Reopen(ctx context.Context, p store.Project, id uuid.UUID, by authz.Actor, ip string) error {
	return s.triage(ctx, p, id, by, ip, audit.DependencyReopened, map[string]any{}, func(q *store.Queries) (int64, error) {
		return q.ReopenDepsAlert(ctx, store.ReopenDepsAlertParams{ProjectID: p.ID, ID: id})
	})
}

func (s *Service) triage(ctx context.Context, p store.Project, id uuid.UUID, by authz.Actor, ip, action string, detail map[string]any,
	change func(*store.Queries) (int64, error)) error {
	tx, err := db.Begin(ctx, s.Pool)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	a, err := q.GetDepsAlert(ctx, store.GetDepsAlertParams{ProjectID: p.ID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	n, err := change(q)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrState
	}
	detail["paquete"], detail["version"], detail["fallo"] = a.Name, a.Version, a.VulnID
	if err := audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: action, ResourceKind: "project", ResourceID: p.Slug, IP: ip,
		Detail: detail}.By(by)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	// Ya está guardado: un fallo al poner al día el aviso no es un fallo del descarte. El próximo cálculo lo repite.
	if err := s.Notice(ctx, p); err != nil {
		slog.WarnContext(ctx, "dependencias: no se pudo poner al día el aviso", "proyecto", p.Slug, "error", err)
	}
	return nil
}

// Notice pone al día el aviso a quien mantiene: avisa cuando hay algo crítico o alto nuevo (uno por cálculo, con todo lo grave
// abierto) y cierra el aviso cuando ya no queda nada.
func (s *Service) Notice(ctx context.Context, p store.Project) error {
	if s.Hub == nil {
		return nil
	}
	rows, err := s.Q.ListDepsAlerts(ctx, store.ListDepsAlertsParams{ProjectID: p.ID, Lim: maxAlertRows})
	if err != nil {
		return err
	}
	var open, fresh []store.ListDepsAlertsRow
	for _, r := range rows {
		if r.ResolvedAt.Valid || r.DismissedAt.Valid || severityRank(r.Severity) < severityRank("high") {
			continue
		}
		open = append(open, r)
		if !r.NotifiedAt.Valid {
			fresh = append(fresh, r)
		}
	}
	if len(open) == 0 {
		if len(rows) > 0 {
			s.Hub.Resolve(ctx, p, notify.KindDependency, subject)
		}
		return nil
	}
	if len(fresh) == 0 {
		return nil
	}
	targets, err := s.maintainers(ctx, p)
	if err != nil {
		return err
	}
	org, err := s.Q.OrgByID(ctx, p.OrgID)
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, len(fresh))
	keys := make([]string, len(fresh))
	tx := uint64(0)
	for i, r := range fresh {
		ids[i], keys[i] = r.ID, r.ID.String()+" "+r.FirstSeenAt.Time.String()
		tx = max(tx, uint64(r.FirstTx))
	}
	slices.Sort(keys)
	sum := sha256.Sum256([]byte(strings.Join(keys, ";")))
	if len(targets) > 0 {
		title, body := noticeText(open)
		if _, err := s.Hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindDependency, Subject: subject, Tx: tx, Targets: targets,
			Title: title, Body: body, Href: "/" + org.Slug + "/" + p.Slug + "/dependencias", Coalesce: true,
			Key: "dependencias:" + p.ID.String() + ":" + hex.EncodeToString(sum[:8])}); err != nil {
			return fmt.Errorf("aviso de dependencias de %s: %w", p.Slug, err) // idioma: no
		}
	}
	return s.Q.MarkDepsNotified(ctx, store.MarkDepsNotifiedParams{ProjectID: p.ID, Ids: ids})
}

// noticeText resume lo grave abierto: cuántos y los primeros paquetes.
func noticeText(open []store.ListDepsAlertsRow) (title, body string) {
	title = fmt.Sprintf("%d fallos graves en dependencias", len(open)) // idioma: no
	if len(open) == 1 {
		title = "Un fallo grave en una dependencia" // idioma: no
	}
	var names []string
	for _, r := range open {
		n := r.Name + " " + r.Version
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	body = strings.Join(names[:min(len(names), 3)], ", ")
	if len(names) > 3 {
		body += fmt.Sprintf(" y %d más", len(names)-3) // idioma: no
	}
	return title, body
}

// maintainers son las personas que mantienen el proyecto y pueden ver sus avisos.
func (s *Service) maintainers(ctx context.Context, p store.Project) ([]uuid.UUID, error) {
	return notify.Maintainers(ctx, s.Q, s.Authz, p)
}
