package web

import (
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	fechas "jighub/internal/fecha"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// Accounts es el servicio de cuentas; la cola retira con él los accesos vencidos.
func (s *Server) Accounts() *accounts.Service { return s.accounts }

// accessDay es cuándo caduca un acceso tal como lo lee una persona, con la hora, y el último día que cuenta, como lo pide el
// campo de fecha; vacíos sin fecha.
func accessDay(t pgtype.Timestamptz) (text, value string) {
	if !t.Valid {
		return "", ""
	}
	u := t.Time.UTC()
	return fechas.Limite(u), u.Add(-time.Second).Format(accounts.AccessDateLayout)
}

// projAccessExpiry pone, cambia o (con el campo vacío) quita la fecha de un acceso directo.
func (s *Server) projAccessExpiry(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	to := ref.Base() + "/ajustes/acceso"
	until, err := accounts.ParseAccessDate(formVal(r, "caduca"))
	if err != nil {
		s.finish(w, r, to, err, "")
		return
	}
	msg := "Fecha quitada: el acceso ya no caduca."
	if until != nil {
		msg = "El acceso caduca el " + fechas.Limite(*until) + "."
	}
	s.finish(w, r, to, s.accounts.SetProjectRoleExpiry(r.Context(), c, ref.Project, id, until), msg)
}
