package accounts

// Revisión periódica de accesos: lo que lleva tiempo sin usarse en una organización (cuentas y credenciales) y retirarlo de
// una vez. Solo se usa la fecha de último uso que hay en la base; lo que no tiene ninguna se dice así, y cuenta desde que se
// dio. Retirar va por los caminos de siempre (RemoveMember, RemoveOutside, DeleteCITrust, RevokeScimToken y los de tokens,
// aplicaciones y runners), así que la auditoría y los recortes son los mismos.

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Días sin uso a partir de los que algo entra en la revisión.
const (
	ReviewDays    = 90
	ReviewMinDays = 30
	ReviewMaxDays = 365
)

// ReviewItem es algo sin usar. Key es como se pide retirarlo.
type ReviewItem struct {
	Key  string `json:"key"`
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Account es la cuenta, o el titular de una credencial.
	Account  string     `json:"account,omitempty"`
	Role     string     `json:"role,omitempty"`
	Agent    bool       `json:"agent,omitempty"`
	Projects []string   `json:"projects,omitempty"`
	LastUsed *time.Time `json:"last_used_at,omitempty"`
	// Since es cuándo se dio; algo dado hace poco no entra aunque no se haya usado.
	Since *time.Time `json:"since,omitempty"`
	// Blocked dice por qué no se puede retirar desde aquí; vacío: se puede.
	Blocked string `json:"blocked,omitempty"`
	// Role y Blocked van en español para los programas; la web los escribe en el idioma de quien mira (RoleIn, BlockedIn).
	role    *reviewRole
	blocked idioma.Texto
}

type reviewRole struct {
	member         bool
	role           authz.Role
	custom, duties []string
}

func (r *reviewRole) in(ctx context.Context) string {
	out := textos.OrgGColaboradorExterno.T(ctx)
	if r.member {
		out = strings.ToLower(r.role.LabelIn(ctx))
	}
	if len(r.custom) > 0 {
		out += textos.OrgGRolPropio.T(ctx, strings.Join(r.custom, textos.OrgGEntreNombres.T(ctx)))
	}
	if len(r.duties) > 0 {
		names := make([]string, len(r.duties))
		for i, duty := range r.duties {
			names[i] = dutyShort[duty].T(ctx)
		}
		out += textos.OrgGCargoDe.T(ctx, strings.Join(names, textos.OrgGY.T(ctx)))
	}
	return out
}

// RoleIn es Role en el idioma de ctx.
func (i ReviewItem) RoleIn(ctx context.Context) string {
	if i.role == nil {
		return i.Role
	}
	return i.role.in(ctx)
}

// BlockedIn es Blocked en el idioma de ctx.
func (i ReviewItem) BlockedIn(ctx context.Context) string {
	if i.blocked == (idioma.Texto{}) {
		return i.Blocked
	}
	return i.blocked.T(ctx)
}

func (i *ReviewItem) cannot(t idioma.Texto) { i.Blocked, i.blocked = t.En(idioma.ES), t }

// AccessReview es la revisión de una organización.
type AccessReview struct {
	Org         string       `json:"org"`
	Days        int          `json:"days"`
	Accounts    []ReviewItem `json:"accounts"`
	Credentials []ReviewItem `json:"credentials"`
	// Remind: a los dueños se les recuerda cada tanto.
	Remind bool `json:"remind"`
}

// Items son las cuentas y las credenciales juntas.
func (r AccessReview) Items() []ReviewItem { return slices.Concat(r.Accounts, r.Credentials) }

// ReviewResult es lo que pasó (o pasaría) con una clave pedida.
type ReviewResult struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Done   bool   `json:"done"`
	Detail string `json:"detail,omitempty"`
	detail idioma.Texto
	cause  error
}

// DetailIn es Detail en el idioma de ctx.
func (r ReviewResult) DetailIn(ctx context.Context) string {
	switch {
	case r.cause != nil:
		return Mensaje(ctx, r.cause)
	case r.detail != (idioma.Texto{}):
		return r.detail.T(ctx)
	}
	return r.Detail
}

func (r *ReviewResult) setDetail(t idioma.Texto) { r.Detail, r.detail = t.En(idioma.ES), t }

// ReviewTools son los caminos de retirar que viven fuera de este paquete. El que falte no se ofrece desde aquí.
type ReviewTools struct {
	AgentToken func(ctx context.Context, c Caller, org store.Organization, id uuid.UUID) error
	App        func(ctx context.Context, c Caller, org store.Organization, id uuid.UUID) error
	Runner     func(ctx context.Context, c Caller, org store.Organization, id uuid.UUID) error
}

const reviewAccount = "cuenta"

func reviewDays(days int) (int, error) {
	if days == 0 {
		return ReviewDays, nil
	}
	if days < ReviewMinDays || days > ReviewMaxDays {
		return 0, errVisto(KindInvalid, func(ctx context.Context) string { return textos.OrgGDiasVan.T(ctx, ReviewMinDays, ReviewMaxDays) })
	}
	return days, nil
}

func latest(times ...*time.Time) *time.Time {
	var out *time.Time
	for _, t := range times {
		if t != nil && (out == nil || t.After(*out)) {
			out = t
		}
	}
	return out
}

// unusedSince: ni se usó ni se dio después de cutoff.
func unusedSince(cutoff time.Time, lastUsed, since *time.Time) bool {
	t := latest(lastUsed, since)
	return t == nil || t.Before(cutoff)
}

var dutyShort = map[string]idioma.Texto{authz.DutySecurity: textos.OrgGCargoSeguridad, authz.DutyBilling: textos.OrgGCargoFacturacion}

// customRoleNames son los roles propios que la cuenta recibe en algún proyecto, por su acceso o por sus equipos.
func (d *accessData) customRoleNames(user uuid.UUID) []string {
	var out []string
	for _, g := range d.direct[user] {
		out = append(out, g.CustomName)
	}
	for _, grants := range d.teams[user] {
		for _, g := range grants {
			out = append(out, g.CustomName)
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	return slices.DeleteFunc(out, func(n string) bool { return n == "" })
}

// staleAccounts son las cuentas con acceso (miembro, o rol a su nombre en un proyecto) sin uso desde cutoff.
func staleAccounts(ctx context.Context, q *store.Queries, org store.Organization, cutoff time.Time) ([]ReviewItem, error) {
	d, err := loadAccess(ctx, q, org, nil)
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	for _, u := range d.accounts {
		if _, member := d.members[u.ID]; member || len(d.direct[u.ID]) > 0 {
			ids = append(ids, u.ID)
		}
	}
	rows, err := q.ListAccountLastUse(ctx, store.ListAccountLastUseParams{OrgID: org.ID, Ids: ids})
	if err != nil {
		return nil, err
	}
	used := map[uuid.UUID]*time.Time{}
	for _, r := range rows {
		used[r.ID] = instant(r.LastUsedAt)
	}
	out := []ReviewItem{}
	for _, u := range d.accounts {
		if !slices.Contains(ids, u.ID) {
			continue
		}
		m, member := d.members[u.ID]
		var since *time.Time
		if member {
			since = instant(m.CreatedAt)
		}
		for _, g := range d.direct[u.ID] {
			since = latest(since, instant(g.CreatedAt))
		}
		// Quien revisa ve lo que se llevaría por delante: los roles propios y los cargos.
		duties := d.duties[u.ID]
		role := &reviewRole{member: member, role: authz.Role(m.Role), custom: d.customRoleNames(u.ID), duties: slices.Clone(duties)}
		if !unusedSince(cutoff, used[u.ID], since) {
			continue
		}
		it := ReviewItem{Key: reviewAccount + ":" + u.ID.String(), Kind: reviewAccount, Name: u.DisplayName, Account: u.Handle, Role: role.in(enEspanol), role: role,
			Agent: u.Kind == "agent", LastUsed: used[u.ID], Since: since}
		switch {
		case member && m.Role == string(authz.RoleOwner):
			it.cannot(textos.OrgGEsDuena)
		case member && m.FromDirectory:
			it.cannot(textos.OrgGLaGestionaScim)
		case len(duties) > 0:
			// Un cargo lo dio un dueño a propósito y se iría con la pertenencia: no sale en una retirada en bloque.
			it.cannot(textos.OrgGTieneCargo)
		}
		out = append(out, it)
	}
	return out, nil
}

// staleCredentials son las credenciales de la organización sin uso desde cutoff.
func staleCredentials(ctx context.Context, q *store.Queries, org uuid.UUID, cutoff time.Time) ([]ReviewItem, error) {
	projects, err := q.ListProjects(ctx, org)
	if err != nil {
		return nil, err
	}
	all, err := orgCredentials(ctx, q, org, projects)
	if err != nil {
		return nil, err
	}
	out := []ReviewItem{}
	for _, x := range all {
		since := x.CreatedAt
		if !unusedSince(cutoff, x.LastUsed, &since) {
			continue
		}
		out = append(out, ReviewItem{Key: x.Kind + ":" + x.ID, Kind: x.Kind, Name: x.Name, Account: x.Account, Projects: x.Projects,
			LastUsed: x.LastUsed, Since: &since})
	}
	return out, nil
}

// block marca lo que quien pregunta no puede retirar desde aquí.
func (r *AccessReview) block(c Caller, tools ReviewTools) {
	for i := range r.Accounts {
		if it := &r.Accounts[i]; it.Blocked == "" && it.Key == reviewAccount+":"+c.Actor.ID.String() {
			it.cannot(textos.OrgGEresTu)
		}
	}
	for i := range r.Credentials {
		it := &r.Credentials[i]
		switch {
		case !c.Actor.IsHuman():
			it.cannot(textos.OrgGRetiraPersona)
		case it.Kind == CredentialSession:
			it.cannot(textos.OrgGSeCierraFicha)
		case it.Kind == CredentialToken && tools.AgentToken == nil,
			it.Kind == CredentialApp && tools.App == nil,
			it.Kind == CredentialRunner && tools.Runner == nil:
			it.cannot(textos.OrgGSeRetiraWeb)
		}
	}
}

// Review es lo que lleva days días (0: 90) sin usarse, con lo que quien pregunta puede retirar.
func (s *Service) Review(ctx context.Context, c Caller, org store.Organization, days int, tools ReviewTools) (AccessReview, error) {
	out := AccessReview{Org: org.Slug, Accounts: []ReviewItem{}, Credentials: []ReviewItem{}}
	if err := s.mustReview(ctx, c, org); err != nil {
		return out, err
	}
	days, err := reviewDays(days)
	if err != nil {
		return out, err
	}
	out.Days = days
	cutoff := s.now().Add(-time.Duration(days) * 24 * time.Hour)
	err = s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) error {
		if out.Accounts, err = staleAccounts(ctx, q, org, cutoff); err != nil {
			return err
		}
		if out.Credentials, err = staleCredentials(ctx, q, org.ID, cutoff); err != nil {
			return err
		}
		out.Remind, err = q.GetAccessReminder(ctx, org.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			out.Remind, err = true, nil
		}
		return err
	})
	out.block(c, tools)
	return out, err
}

func (s *Service) mustReview(ctx context.Context, c Caller, org store.Organization) error {
	if err := s.must(ctx, c, authz.OrgAccessReview, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if c.Actor.Token.ProjectBounded(org.ID) {
		return s.denied(ctx, c, &org.ID, authz.OrgAccessReview, "org", org.Slug)
	}
	return nil
}

// RemoveUnused retira las claves pedidas. Solo lo que sigue en la revisión de esos días y no está bloqueado: con este permiso
// no se quita nada que esté en uso. Sin confirm no toca nada y dice qué haría. Cada una va por su cuenta: lo que falle no
// para a las demás.
func (s *Service) RemoveUnused(ctx context.Context, c Caller, org store.Organization, days int, keys []string, confirm bool, tools ReviewTools) ([]ReviewResult, error) {
	review, err := s.Review(ctx, c, org, days, tools)
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, errFijo(KindInvalid, textos.OrgGEligeQueRetirar)
	}
	items := map[string]ReviewItem{}
	for _, it := range review.Items() {
		items[it.Key] = it
	}
	out := []ReviewResult{}
	done := 0
	seen := map[string]bool{}
	for _, key := range keys {
		if seen[key] {
			continue
		}
		seen[key] = true
		it, listed := items[key]
		res := ReviewResult{Key: key, Name: it.Name}
		if it.Kind == reviewAccount {
			res.Name = "@" + it.Account
		}
		switch {
		case !listed:
			res.setDetail(textos.OrgGNoEnRevision)
		case it.Blocked != "":
			res.Detail, res.detail = it.Blocked, it.blocked
		case !confirm:
			res.setDetail(textos.OrgGSeRetiraria)
		default:
			if err := s.retire(ctx, c, org, it, tools); err != nil {
				var e *Error
				if errors.As(err, &e) {
					res.Detail, res.cause = e.Msg, e
				} else {
					slog.ErrorContext(ctx, "revisión de accesos: no se pudo retirar", "clave", key, "error", err) // idioma: no (registro)
					res.setDetail(textos.OrgGNoSePudoRetirar)
				}
			} else {
				res.Done = true
				done++
			}
		}
		out = append(out, res)
	}
	if done == 0 {
		return out, nil
	}
	return out, s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) error {
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.AccessReviewApplied, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"retirados": done, "días": review.Days}}.By(c.Actor)) // idioma: no (auditoría)
	})
}

func (s *Service) retire(ctx context.Context, c Caller, org store.Organization, it ReviewItem, tools ReviewTools) error {
	kind, raw, _ := strings.Cut(it.Key, ":")
	id, err := uuid.Parse(raw)
	if err != nil {
		return errFijo(KindInvalid, textos.OrgGClaveNoValida)
	}
	switch kind {
	case reviewAccount:
		member := false
		if err := s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) error {
			_, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: id})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			member = err == nil
			return err
		}); err != nil {
			return err
		}
		if member {
			return s.removeMember(ctx, c, org, id, authz.OrgAccessReview)
		}
		return s.removeOutside(ctx, c, org, id, authz.OrgAccessReview)
	case CredentialCI:
		return s.DeleteCITrust(ctx, c, CITarget{Org: org}, id)
	case CredentialSCIM:
		return s.RevokeScimToken(ctx, c, org, id)
	case CredentialToken:
		return tools.AgentToken(ctx, c, org, id)
	case CredentialApp:
		return tools.App(ctx, c, org, id)
	case CredentialRunner:
		return tools.Runner(ctx, c, org, id)
	}
	return errFijo(KindInvalid, textos.OrgGNoSeRetiraAqui)
}

// SetAccessReminder enciende o apaga el recordatorio a los dueños. Apagarlo es de una persona: el aviso vigila también los
// accesos de los agentes, y uno no se quita de encima a quien lo mira.
func (s *Service) SetAccessReminder(ctx context.Context, c Caller, org store.Organization, on bool) error {
	if err := s.mustReview(ctx, c, org); err != nil {
		return err
	}
	if !on && !c.Actor.IsHuman() {
		return errFijo(KindForbidden, textos.OrgGRecordatorioPersona)
	}
	can := s.allowed(c, authz.OrgAccessReview, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		if err := q.SetAccessReminder(ctx, store.SetAccessReminderParams{OrgID: org.ID, Remind: on}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.AccessReminderToggle, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"encendido": on}}.By(c.Actor))
	})
}

// AccessReminder es un recordatorio que toca mandar.
type AccessReminder struct {
	Org         store.Organization
	Owners      []uuid.UUID
	Accounts    int
	Credentials int
}

// DueAccessReminders son las organizaciones a las que hoy toca recordar la revisión: llevan ReviewDays sin recordatorio, lo
// tienen encendido y hay algo sin usar. No mira a ninguna persona que pregunte: lo corre el reloj.
func (s *Service) DueAccessReminders(ctx context.Context) ([]AccessReminder, error) {
	all := rls.Maintenance(ctx, "recordatorio de revisión de accesos: qué organizaciones tienen algo sin usar") // idioma: no (etiqueta interna de la base)
	cutoff := s.now().Add(-ReviewDays * 24 * time.Hour)
	ids, err := s.q.ListOrgsDueAccessReminder(all, pgtype.Timestamptz{Time: cutoff, Valid: true})
	if err != nil {
		return nil, err
	}
	var out []AccessReminder
	for _, id := range ids {
		org, err := s.q.GetOrg(all, id)
		if err != nil {
			return out, err
		}
		r := AccessReminder{Org: org}
		if err := s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) error {
			accounts, err := staleAccounts(ctx, q, org, cutoff)
			if err != nil {
				return err
			}
			creds, err := staleCredentials(ctx, q, org.ID, cutoff)
			if err != nil {
				return err
			}
			// Lo que no se puede retirar (dueñas, lo del directorio) no es motivo para escribir a nadie.
			r.Accounts = len(slices.DeleteFunc(accounts, func(i ReviewItem) bool { return i.Blocked != "" }))
			r.Credentials = len(creds)
			r.Owners, err = q.ListOrgOwnerIDs(ctx, org.ID)
			return err
		}); err != nil {
			return out, err
		}
		if r.Accounts+r.Credentials > 0 && len(r.Owners) > 0 {
			out = append(out, r)
		}
	}
	return out, nil
}

// AccessReminded anota que el recordatorio salió: el siguiente, dentro de ReviewDays.
func (s *Service) AccessReminded(ctx context.Context, org uuid.UUID) error {
	return s.txIn(ctx, &org, func(ctx context.Context, q *store.Queries) error {
		return q.MarkAccessReminded(ctx, org)
	})
}
