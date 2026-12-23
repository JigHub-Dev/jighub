package web

// Lo que se le dice a cada quien cuando a la instalación le falta `act_as` en jig: a quien la administra, la línea exacta de
// jigd.toml; al resto, a quién pedírselo. La ruta y el usuario del sistema solo los ve quien administra.

import (
	"context"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"strings"

	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) actAsNotice(ctx context.Context, u *store.User) *vbase.ActAsNotice {
	n := &vbase.ActAsNotice{Admin: u != nil && u.IsInstanceAdmin}
	if !n.Admin {
		handles, err := s.q.ListInstanceAdminHandles(ctx)
		if err != nil {
			slog.Warn("no se pudo leer quién administra la instalación", "error", err)
		}
		for i, h := range handles {
			handles[i] = "@" + h
		}
		n.Admins = strings.Join(handles, ", ")
		return n
	}
	// jigd.toml vive en el hogar de jigd, que es la carpeta de su socket.
	n.File = filepath.Join(filepath.Dir(s.cfg.JigdSocket), "jigd.toml")
	if home, err := os.UserHomeDir(); err == nil {
		if rest, ok := strings.CutPrefix(n.File, home+string(filepath.Separator)); ok {
			n.File = "~/" + rest
		}
	}
	name := "usuario-que-corre-jighub"
	if me, err := user.Current(); err == nil {
		name = me.Username
	}
	n.Allow = "allow = [\"" + name + "\"]"
	n.Lines = "[delegates]\n" + n.Allow
	return n
}
