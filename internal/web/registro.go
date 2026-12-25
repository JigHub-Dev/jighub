package web

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/hojacsv"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// Ajustes → Registro de seguridad (docs/diseno/registro-de-seguridad.md). Solo lo de quien mira.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /ajustes/registro", s.acct(s.securityLogView))
		g.HandleFunc("GET /ajustes/registro.csv", s.acct(s.securityLogCSV))
	})
	vbase.AuditLabels[audit.RecoveryLinkCreated] = "Emitió un enlace de recuperación de la cuenta"
	vbase.AuditLabels[audit.AccountLoginFailed] = "Intento de entrada fallido"
	if vbase.AuditLabels[audit.AccessClosed] == "" {
		vbase.AuditLabels[audit.AccessClosed] = "Cerró o revocó de golpe accesos de la cuenta"
	}
}

// securityLogFilterOf lee los filtros de la URL. Una fecha mal escrita se ignora y se avisa.
func securityLogFilterOf(r *http.Request, now time.Time) (f accounts.SecurityLogFilter, form vadmin.AuditForm, warn string) {
	q := r.URL.Query()
	if k := q.Get("tipo"); accounts.ValidSecurityLogKind(k) {
		f.Kind, form.Action = k, k
	}
	if v := q.Get("desde"); v != "" {
		if d, err := time.Parse("2006-01-02", v); err == nil {
			f.From, form.From = d, v
		} else {
			warn = "La fecha inicial no es válida: se usaron los últimos 30 días."
		}
	}
	if v := q.Get("hasta"); v != "" {
		if d, err := time.Parse("2006-01-02", v); err == nil {
			f.Until, form.To = d.AddDate(0, 0, 1), v // «hasta» incluye ese día
		} else {
			warn = "La fecha final no es válida: se ignoró."
		}
	}
	if f.From.IsZero() {
		form.From = now.UTC().AddDate(0, 0, -accounts.AuditDefaultDays).Format("2006-01-02")
		f.From, _ = time.Parse("2006-01-02", form.From)
	}
	return f, form, warn
}

// securityLogForeignKeys es lo que se enseña del detalle de una línea que no hizo la persona: el resto puede nombrar a otras.
var securityLogForeignKeys = []string{"rol", "organización", "nueva", "origen", "de", "a", "tokens_revocados", "tokens_recortados",
	"autorizaciones_revocadas", "autorizaciones_recortadas", "runners_revocados", "host_destino", "webhooks", "externo"}

// securityLogRow prepara una línea para la persona user: de lo que hizo otro no salen su nombre, su dirección ni su detalle
// libre. La excepción es la dirección de un intento de entrada fallido: nadie sabe quién fue y es lo que permite reconocerlo.
func securityLogRow(user store.User, a store.ListAccountLogRow) (vbase.AuditRow, []byte) {
	row := vbase.AuditRow{At: a.At.Time, Action: vbase.AuditLabel(a.Action), Resource: auditResource(a.ResourceKind, a.ResourceID), Result: a.Result, OrgSlug: a.OrgSlug}
	detail := a.Detail
	if a.ActorID != nil && *a.ActorID == user.ID {
		row.Actor, row.IP = "tú", a.Ip
	} else {
		switch {
		case a.ActorKind == audit.ActorScim:
			row.Actor = "directorio de @" + a.OrgSlug
		case a.ActorKind == "system" || a.Action == audit.AccessCut || a.Action == audit.ProjectTransferNotice || a.Action == audit.OrgWebhookNotice || a.Action == audit.OrgWebhookReview || a.Action == audit.ScimMarkNotice || a.Action == audit.OrgRemoved:
			row.Actor = "jighub"
		case a.OrgSlug != "":
			row.Actor = "administración de @" + a.OrgSlug
		default:
			row.Actor = "administración de la instalación"
		}
		var all map[string]any
		_ = json.Unmarshal(a.Detail, &all)
		keep := map[string]any{}
		for _, k := range securityLogForeignKeys {
			if v, ok := all[k]; ok {
				keep[k] = v
			}
		}
		if v, ok := all["motivo"]; ok && a.ActorKind == "system" { // frases fijas de jighub
			keep["motivo"] = v
		}
		// Cuántos accesos se cortaron, solo si fue en su cuenta: al cortarlos todos, los totales son de toda la instalación.
		if a.Action == audit.AccessClosed && a.ResourceKind == "user" {
			for _, k := range []string{"sesiones", "tokens", "aplicaciones"} {
				if v, ok := all[k]; ok {
					keep[k] = v
				}
			}
		}
		// Quién aprobó la entrada en un equipo sí sale con su nombre: es lo que la persona necesita para reclamar.
		if a.Action == audit.TeamJoined {
			keep["equipo"], keep["aprobado_por"] = all["equipo"], all["aprobado_por"]
			if by, ok := all["aprobado_por"].(string); ok {
				row.Actor = "@" + by
			}
		}
		if a.Action == audit.TeamLeft { // y quién la quitó, por lo mismo
			keep["equipo"] = all["equipo"]
			if by, ok := all["por"].(string); ok {
				row.Actor = "@" + by
			}
		}
		if a.Action == audit.AccountLoginFailed { // frases fijas de jighub
			row.Actor, row.IP = "sin identificar", a.Ip
			for _, k := range []string{"con", "aviso"} {
				if v, ok := all[k]; ok {
					keep[k] = v
				}
			}
		}
		detail, _ = json.Marshal(keep)
	}
	row.Detail = auditDetail(detail)
	return row, detail
}

func (s *Server) securityLogFail(w http.ResponseWriter, r *http.Request, err error) {
	switch accounts.KindOf(err) {
	case accounts.KindForbidden:
		s.fail(w, r, http.StatusForbidden, "Este registro pide tu propia sesión", err.Error())
	case accounts.KindInvalid:
		s.fail(w, r, http.StatusBadRequest, "Esos filtros no valen", err.Error())
	default:
		slog.Error("registro de seguridad", "ruta", r.URL.Path, "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tu registro de seguridad", "Es un fallo nuestro; mira el registro del servidor.")
	}
}

func (s *Server) securityLogView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	now := time.Now()
	f, form, warn := securityLogFilterOf(r, now)
	before, _ := strconv.ParseInt(r.URL.Query().Get("antes"), 10, 64)
	const page = 50
	rows, err := s.accounts.SecurityLog(r.Context(), c, f, before, page+1)
	if err != nil {
		s.securityLogFail(w, r, err)
		return
	}
	vm := vcuentas.SecurityLogVM{Page: s.pageFor(w, r, u, "Registro de seguridad", "ajustes", vbase.Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, vbase.Crumb{Label: "Registro de seguridad"}), Form: form}
	if warn != "" && vm.Flash == "" {
		vm.FlashKind, vm.Flash = "aviso", warn
	}
	vm.Kinds = []vbase.AuditOption{{Value: "", Label: "Todo"}}
	for _, k := range accounts.SecurityLogKinds() {
		vm.Kinds = append(vm.Kinds, vbase.AuditOption{Value: k.Key, Label: k.Label})
	}
	qs := url.Values{}
	if form.Action != "" {
		qs.Set("tipo", form.Action)
	}
	if form.From != now.UTC().AddDate(0, 0, -accounts.AuditDefaultDays).Format("2006-01-02") {
		qs.Set("desde", form.From)
	}
	if form.To != "" {
		qs.Set("hasta", form.To)
		vm.Window = "Del " + form.From + " al " + form.To + "."
	} else {
		vm.Window = "Desde el " + form.From + "."
	}
	vm.Active = len(qs) > 0
	vm.CSV = "/ajustes/registro.csv"
	if len(qs) > 0 {
		vm.CSV += "?" + qs.Encode()
	}
	for i, a := range rows {
		if i == page {
			qs.Set("antes", strconv.FormatInt(rows[page-1].ID, 10))
			vm.Next = "/ajustes/registro?" + qs.Encode()
			break
		}
		row, _ := securityLogRow(u, a)
		vm.Rows = append(vm.Rows, row)
	}
	noStore(w)
	s.render(w, r, http.StatusOK, vcuentas.SecurityLogPage(vm))
}

func (s *Server) securityLogCSV(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	f, _, _ := securityLogFilterOf(r, time.Now())
	x, err := s.accounts.OpenSecurityLogExport(r.Context(), c, f)
	if err != nil {
		s.securityLogFail(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="registro-%s-%s.csv"`, u.Handle, time.Now().UTC().Format("20060102")))
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("\xEF\xBB\xBF")) // para que Excel lea bien las tildes
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"fecha_utc", "accion", "descripcion", "quien", "organizacion", "recurso", "resultado", "ip", "detalle"})
	err = x.Each(r.Context(), func(a store.ListAccountLogRow) error {
		row, detail := securityLogRow(u, a)
		return cw.Write([]string{row.At.UTC().Format(time.RFC3339), a.Action, hojacsv.Celda(row.Action), hojacsv.Celda(row.Actor), hojacsv.Celda(row.OrgSlug),
			hojacsv.Celda(strings.TrimSpace(a.ResourceKind + " " + a.ResourceID)), a.Result, hojacsv.Celda(row.IP), hojacsv.Celda(string(detail))})
	})
	cw.Flush()
	if err == nil {
		err = cw.Error()
	}
	if err != nil {
		slog.Error("descarga del registro de seguridad interrumpida", "error", err)
	}
}
