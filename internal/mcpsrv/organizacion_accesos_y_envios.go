package mcpsrv

// Tres lecturas de administración que solo estaban en `jh`: quién tiene acceso directo a un proyecto (`jh proyecto acceso`,
// …/access) y los nombres de jig sin vincular (`jh organizacion nombres-sin-vincular`), en list_members; y cómo va el envío
// de la auditoría a sus destinos (`jh organizacion envios-auditoria`), en audit_log. Dar o quitar acceso no va aquí.

import (
	"context"
	"errors"
	"strings"
	"time"

	"jighub/internal/enclaro"
)

// directAccess es list_members con project: quién tiene acceso dado en el propio proyecto.
func (s *session) directAccess(ctx context.Context, in membersInput) (string, error) {
	if in.Org != "" || in.UnlinkedNames || in.Search != "" || in.Role != "" || in.Kind != "" || in.CSV {
		return "", errors.New("«project» va solo, con cursor")
	}
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d page[struct {
		Kind      string     `json:"kind"`
		Handle    string     `json:"handle"`
		Account   string     `json:"account_kind"`
		Role      string     `json:"role"`
		ExpiresAt *time.Time `json:"expires_at"`
	}]
	if err := s.get(ctx, withCursor(base+"/access", in.Cursor), &d); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(d.Data) == 0 {
		t.line("Nadie tiene un acceso directo: el que hay viene de la organización.")
	}
	for _, a := range d.Data {
		kind, who, until := t.inline(a.Account, 20), "@"+t.inline(a.Handle, 80), ""
		if a.Kind == "team" {
			kind, who = "equipo", t.inline(a.Handle, 80)
		}
		if a.ExpiresAt != nil {
			until = " · hasta " + day(*a.ExpiresAt)
		}
		t.line("%s %s %s%s", who, kind, enclaro.Rol(a.Role), until)
	}
	d.more(t)
	return t.finish(), nil
}

// unlinkedNames es list_members con unlinked_names: los nombres con los que jig firmó cambios y no son de ninguna cuenta.
func (s *session) unlinkedNames(ctx context.Context, in membersInput) (string, error) {
	if in.Search != "" || in.Role != "" || in.Kind != "" || in.CSV {
		return "", errors.New("«unlinked_names» va con org, y con cursor")
	}
	path, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	var d page[struct {
		Name     string    `json:"name"`
		Changes  int64     `json:"changes"`
		Projects []string  `json:"projects"`
		Last     time.Time `json:"last_change_at"`
	}]
	if err := s.get(ctx, withCursor(path+"/unlinked-names", in.Cursor), &d); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(d.Data) == 0 {
		t.line("Todos los nombres están vinculados.")
		return t.finish(), nil
	}
	t.open()
	for _, x := range d.Data {
		t.line("- %s · cambios: %d · %s · %s", t.inline(x.Name, 100), x.Changes, t.inline(strings.Join(x.Projects, ", "), 300), day(x.Last))
	}
	t.close()
	d.more(t)
	return t.finish(), nil
}

// auditStreams es audit_log con streams.
func (s *session) auditStreams(ctx context.Context, in auditLogInput) (string, error) {
	path, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	var d page[struct {
		Name    string `json:"name"`
		Kind    string `json:"kind"`
		Host    string `json:"host"`
		State   string `json:"state"`
		Pending int64  `json:"pending"`
		Lag     int64  `json:"lag_seconds"`
		Dropped int64  `json:"dropped"`
	}]
	if err := s.get(ctx, withCursor(path+"/audit-streams", in.Cursor), &d); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(d.Data) == 0 {
		t.line("La organización no envía su auditoría a ningún destino.")
		return t.finish(), nil
	}
	for _, x := range d.Data {
		t.line("- %s · %s · %s · %s · pendientes %d, retraso %d s, descartados %d", t.inline(x.Name, 100), t.inline(x.Kind, 40), t.inline(x.Host, 200), t.inline(enClaro(x.State), 40), x.Pending, x.Lag, x.Dropped)
	}
	d.more(t)
	return t.finish(), nil
}
