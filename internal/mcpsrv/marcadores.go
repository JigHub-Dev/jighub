package mcpsrv

// Los marcadores (nombres de un @N) desde MCP, como `jh marcadores`. Todo lo decide /api/v1. Nombres, motivos y autores son
// texto ajeno.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type markerListInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"tronco de una versión; sin él, principal"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	History string `json:"history,omitempty" jsonschema:"nombre de un marcador: en vez de la lista, su historia (cada movimiento, quién y por qué)"`
	textInput
}

type markerInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Action  string `json:"action" jsonschema:"create, move, delete o protect"`
	Name    string `json:"name" jsonschema:"nombre del marcador, con o sin @; en protect, el patrón, como v*"`
	Change  uint64 `json:"change,omitempty" jsonschema:"N del @N al que apunta (create y move)"`
	Kind    string `json:"kind,omitempty" jsonschema:"solo en create: fixed (no se mueve, como una etiqueta; por defecto) o moving"`
	Reason  string `json:"reason" jsonschema:"por qué, en una línea; queda en la historia"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"tronco de una versión; sin él, principal"`
	idemInput
}

type markerItem struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Tx         uint64 `json:"tx"`
	Reason     string `json:"reason"`
	CreatedBy  string `json:"created_by"`
	Protected  bool   `json:"protected"`
	RevertedBy uint64 `json:"reverted_by"`
}

func registerMarkers(srv *mcp.Server, s *session) {
	add(srv, "list_markers", "Listar marcadores", "Los marcadores de un proyecto (@verde, versiones, propios); con history, quién movió uno, cuándo y por qué.", true, s.listMarkers)
	addCreate(srv, "manage_marker", "Crear, mover, borrar o proteger marcadores", "create (name, change, reason), move, delete o protect (name es un patrón como v*; pide project.settings y por aquí no se quita). Borrar no se deshace ni se reutiliza el nombre: lo hace una persona. Mover, solo si te lo pidieron. Un nombre protegido solo lo toca quien mantiene. Pide project.land.", s.manageMarker)
}

func markersPath(project, trunk string, q url.Values) (string, string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", "", err
	}
	if t := strings.TrimSpace(trunk); t != "" {
		q.Set("trunk", t)
	}
	tail := ""
	if len(q) > 0 {
		tail = "?" + q.Encode()
	}
	return base + "/markers", tail, nil
}

func (s *session) listMarkers(ctx context.Context, in markerListInput) (string, error) {
	q := url.Values{}
	if strings.TrimSpace(in.History) != "" {
		return s.markerHistory(ctx, in)
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	path, tail, err := markersPath(in.Project, in.Trunk, q)
	if err != nil {
		return "", err
	}
	var pg page[markerItem]
	if err := s.get(ctx, path+tail, &pg); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(pg.Data) == 0 {
		t.line("No hay marcadores.")
		return t.finish(), nil
	}
	t.line("Marcadores de %s:", in.Project)
	t.open()
	for _, m := range pg.Data {
		kind := "del servidor"
		switch m.Kind {
		case "fixed":
			kind = "fijo"
		case "moving":
			kind = "móvil"
		}
		if m.Protected {
			kind += ", protegido"
		}
		line := "- @" + t.path(m.Name) + " (" + kind + ") en @" + strconv.FormatUint(m.Tx, 10)
		if m.RevertedBy > 0 {
			line += ", revertido con @" + strconv.FormatUint(m.RevertedBy, 10)
		}
		if m.CreatedBy != "" {
			line += " por " + t.inline(m.CreatedBy, 80)
		}
		if m.Reason != "" {
			line += ": " + t.inline(m.Reason, 200)
		}
		t.line("%s", line)
	}
	t.close()
	if pg.Next != "" {
		t.line("Hay más: cursor=%s", pg.Next)
	}
	return t.finish(), nil
}

func (s *session) manageMarker(ctx context.Context, in markerInput) (string, error) {
	name := strings.TrimPrefix(strings.TrimSpace(in.Name), "@")
	if name == "" || name == "." || name == ".." {
		return "", errors.New("«name» es el nombre del marcador")
	}
	if in.Action == "protect" {
		return s.protectMarker(ctx, in.Project, name)
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		return "", errors.New("falta reason: por qué, en una línea")
	}
	q := url.Values{}
	if in.Action == "delete" {
		q.Set("reason", reason)
	}
	path, tail, err := markersPath(in.Project, in.Trunk, q)
	if err != nil {
		return "", err
	}
	if (in.Action == "create" || in.Action == "move") && in.Change == 0 {
		return "", errors.New("«change» es el N del @N al que apunta")
	}
	at := "@" + strconv.FormatUint(in.Change, 10)
	switch in.Action {
	case "create":
		kind := in.Kind
		if kind == "" {
			kind = "fixed"
		}
		if err := s.post(ctx, path+tail, map[string]any{"name": name, "kind": kind, "tx": in.Change, "reason": reason}, nil); err != nil {
			return "", err
		}
		return "Creado @" + name + " en " + at + " de " + in.Project + ".", nil
	case "move":
		if err := s.post(ctx, path+"/"+url.PathEscape(name)+"/move"+tail, map[string]any{"tx": in.Change, "reason": reason}, nil); err != nil {
			return "", err
		}
		return "@" + name + " de " + in.Project + " apunta ahora a " + at + ".", nil
	case "delete":
		if err := s.call(ctx, http.MethodDelete, path+"/"+url.PathEscape(name)+tail, nil, nil); err != nil {
			return "", err
		}
		return "Borrado @" + name + " de " + in.Project + ". El nombre no se vuelve a usar.", nil
	}
	return "", errors.New("«action» es create, move, delete o protect")
}

// protectMarker suma un patrón a los marcadores protegidos (la API guarda la lista entera). Quitar uno no se hace desde aquí.
func (s *session) protectMarker(ctx context.Context, project, pattern string) (string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	path := base + "/protected-markers"
	var now struct {
		Patterns []string `json:"patterns"`
	}
	mark, err := s.getTagged(ctx, path, &now)
	if err != nil {
		return "", err
	}
	if slices.Contains(now.Patterns, pattern) {
		return "«" + pattern + "» ya estaba protegido en " + project + ".", nil
	}
	// Si la lista cambió entre leerla y guardarla, 412: al repetir se suma a la de entonces.
	if err := s.call(ifMatch(ctx, mark), http.MethodPut, path, map[string]any{"patterns": append(now.Patterns, pattern)}, nil); err != nil {
		return "", err
	}
	return "Protegido «" + pattern + "» en " + project + ": los marcadores que casen solo los crea, mueve o borra quien mantiene. Quitarlo no se hace desde aquí.", nil
}

func (s *session) markerHistory(ctx context.Context, in markerListInput) (string, error) {
	name := strings.TrimPrefix(strings.TrimSpace(in.History), "@")
	if name == "" || name == "." || name == ".." {
		return "", errors.New("«history» es el nombre de un marcador")
	}
	path, tail, err := markersPath(in.Project, in.Trunk, url.Values{})
	if err != nil {
		return "", err
	}
	var h struct {
		Tx     uint64 `json:"tx"`
		Events []struct {
			Op     string    `json:"op"`
			Tx     uint64    `json:"tx"`
			From   uint64    `json:"from"`
			By     string    `json:"by"`
			Reason string    `json:"reason"`
			At     time.Time `json:"at"`
		} `json:"events"`
		Truncated bool `json:"truncated"`
	}
	if err := s.get(ctx, path+"/"+url.PathEscape(name)+"/history"+tail, &h); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("@%s está en @%d.", t.path(name), h.Tx)
	if len(h.Events) == 0 {
		t.line("No guarda historia.")
		return t.finish(), nil
	}
	t.open()
	for _, e := range h.Events {
		what := "creado en @" + strconv.FormatUint(e.Tx, 10)
		switch e.Op {
		case "move":
			what = "movido de @" + strconv.FormatUint(e.From, 10) + " a @" + strconv.FormatUint(e.Tx, 10)
		case "delete":
			what = "borrado"
		}
		t.line("- %s %s por %s: %s", e.At.Format(time.RFC3339), what, t.inline(e.By, 80), t.inline(e.Reason, 300))
	}
	t.close()
	if h.Truncated {
		t.line("Hay movimientos más viejos que no salen.")
	}
	return t.finish(), nil
}
