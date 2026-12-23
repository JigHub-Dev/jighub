package mcpsrv

// Bloqueos personales de la cuenta del token. Todo lo decide /api/v1: solo de una persona, con user.blocks.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type noBlocksInput struct{}

type setBlockInput struct {
	User    string `json:"user" jsonschema:"nombre de usuario de la cuenta"`
	Blocked bool   `json:"blocked" jsonschema:"true bloquea; false quita el bloqueo"`
}

func registerUserBlocks(srv *mcp.Server, s *session) {
	add(srv, "my_blocks", "A quién tienes bloqueado", "Las cuentas que tiene bloqueadas la persona de esta conexión. Necesita el permiso user.blocks; un agente no puede.", true, s.myBlocks)
	add(srv, "set_block", "Bloquear o desbloquear", "Bloquea o desbloquea una cuenta por la persona (quita seguimientos, que no vuelven). Solo si te lo pidieron. Pide user.blocks.", false, s.setBlock)
}

func (s *session) myBlocks(ctx context.Context, _ noBlocksInput) (string, error) {
	var out json.RawMessage
	if err := s.get(ctx, "/api/v1/user/blocks", &out); err != nil {
		return "", err
	}
	return string(out), nil
}

func (s *session) setBlock(ctx context.Context, in setBlockInput) (string, error) {
	user := strings.TrimPrefix(strings.TrimSpace(in.User), "@")
	if user == "" {
		return "", errors.New("«user» es el nombre de usuario de la cuenta")
	}
	method, done := http.MethodPut, "Bloqueada."
	if !in.Blocked {
		method, done = http.MethodDelete, "Desbloqueada."
	}
	if err := s.call(ctx, method, "/api/v1/user/blocks/"+url.PathEscape(user), nil, nil); err != nil {
		return "", err
	}
	return done, nil
}
