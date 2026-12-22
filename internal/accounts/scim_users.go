package accounts

// SCIM Users: personas de la organización.
//
// Reglas que valen para todo este archivo:
//   - SCIM nunca crea, degrada ni desactiva a un dueño, y nunca da el rol de dueño (el máximo es mantenedor).
//   - Los agentes no aparecen ni se tocan.
//   - Si la cuenta ya existe (mismo correo) se enlaza, no se duplica, y su perfil sigue siendo de su dueña: solo las cuentas
//     que SCIM creó reciben cambios de nombre y de correo.
//   - En la nube, a una cuenta que el directorio no creó (o que salió por su cuenta) no la suma: la invita, y entra cuando
//     lo acepta o cuando ella entra por el inicio de sesión único de la organización.
//   - «active: false» quita el acceso a la organización (miembro, equipos y accesos directos a sus proyectos) y revoca los
//     tokens y sesiones que quedan sin uso; la cuenta y sus datos no se borran. Reactivar devuelve el rol que tenía.

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/miembros"
	"jighub/internal/notify"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/sso"
	"jighub/internal/store"
)

// ScimUser es una persona tal como la ve SCIM.
type ScimUser struct {
	ID          uuid.UUID
	Handle      string
	DisplayName string
	Email       string
	UserName    string // el que mandó el proveedor; si no hay, el correo o el nombre de la cuenta
	ExternalID  string
	Active      bool
	Role        string // rol de organización (el guardado, si está desactivada)
	Managed     bool   // SCIM creó la cuenta: puede cambiarle nombre y correo
	Linked      bool   // SCIM ya la conoce (tiene fila de enlace)
	Created     time.Time
	Modified    time.Time
}

// ScimUserFilter son los criterios de `filter=` que jighub entiende. Cada campo vacío no filtra.
type ScimUserFilter struct {
	UserName   string
	ExternalID string
	ID         string
}

// ScimUserInput son los datos que manda el proveedor (alta, PUT o PATCH). Un puntero nulo es «no se menciona»;
// un texto vacío en ExternalID lo borra.
type ScimUserInput struct {
	UserName    *string
	ExternalID  *string
	DisplayName *string
	Email       *string
	Active      *bool
	Role        *string
}

const (
	scimMaxUserName = 254
	scimMaxName     = 80
)

func scimUserOf(r store.ScimListUsersRow) ScimUser {
	u := ScimUser{ID: r.ID, Handle: r.Handle, DisplayName: r.DisplayName, Managed: r.ScimCreated, Linked: r.Linked}
	if r.Email != nil {
		u.Email = *r.Email
	}
	switch {
	case r.UserName != nil:
		u.UserName = *r.UserName
	case u.Email != "":
		u.UserName = strings.ToLower(u.Email)
	default:
		u.UserName = r.Handle
	}
	if r.ExternalID != nil {
		u.ExternalID = *r.ExternalID
	}
	u.Active = r.MemberRole != "" && !r.DisabledAt.Valid
	u.Role = r.MemberRole
	if r.MemberRole == "" && r.StoredRole != nil {
		u.Role = *r.StoredRole
	}
	u.Created = r.CreatedAt.Time
	if r.JoinedAt.Valid {
		u.Created = r.JoinedAt.Time
	}
	u.Modified = u.Created
	for _, t := range []time.Time{r.UpdatedAt.Time, r.LinkUpdatedAt.Time, r.JoinedAt.Time} {
		if t.After(u.Modified) {
			u.Modified = t
		}
	}
	return u
}

func optText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func userFilterParams(org uuid.UUID, f ScimUserFilter) (store.ScimListUsersParams, bool) {
	p := store.ScimListUsersParams{OrgID: org, UserName: optText(strings.ToLower(strings.TrimSpace(f.UserName))), ExternalID: optText(f.ExternalID)}
	if f.ID != "" {
		id, err := uuid.Parse(f.ID)
		if err != nil {
			return p, false // un id que no es uuid no existe
		}
		p.OnlyID = &id
	}
	return p, true
}

// ScimListUsers lista las personas del alcance de SCIM con paginación (start desde 1). total cuenta todas las que cumplen el filtro.
func (s *Service) ScimListUsers(ctx context.Context, p ScimPrincipal, f ScimUserFilter, start, count int) ([]ScimUser, int, error) {
	params, ok := userFilterParams(p.Org.ID, f)
	if !ok {
		return nil, 0, nil
	}
	if start < 1 {
		start = 1
	}
	if count < 0 {
		count = 0
	}
	params.Off, params.Lim = int32(start-1), int32(count)
	var out []ScimUser
	var total int32
	err := s.tx(ctx, &p.Org.ID, func(q *store.Queries) error {
		n, err := q.ScimCountUsers(ctx, store.ScimCountUsersParams{OrgID: params.OrgID, UserName: params.UserName, ExternalID: params.ExternalID, OnlyID: params.OnlyID})
		if err != nil {
			return err
		}
		total = n
		if count == 0 {
			return nil
		}
		rows, err := q.ScimListUsers(ctx, params)
		if err != nil {
			return err
		}
		for _, r := range rows {
			out = append(out, scimUserOf(r))
		}
		return nil
	})
	return out, int(total), err
}

// ScimGetUser devuelve una persona del alcance de SCIM.
func (s *Service) ScimGetUser(ctx context.Context, p ScimPrincipal, id uuid.UUID) (ScimUser, error) {
	var out ScimUser
	err := s.tx(ctx, &p.Org.ID, func(q *store.Queries) error {
		r, err := scimLoadUser(ctx, q, p.Org.ID, id)
		out = scimUserOf(r)
		return err
	})
	return out, err
}

func scimLoadUser(ctx context.Context, q *store.Queries, org, id uuid.UUID) (store.ScimListUsersRow, error) {
	rows, err := q.ScimListUsers(ctx, store.ScimListUsersParams{OrgID: org, OnlyID: &id, Lim: 1})
	if err != nil {
		return store.ScimListUsersRow{}, err
	}
	if len(rows) == 0 {
		return store.ScimListUsersRow{}, notFound("Ese usuario no existe en esta organización.")
	}
	return rows[0], nil
}

// normalizeUserName deja el userName listo para guardar y comparar: sin espacios, en minúsculas, sin caracteres de control.
func normalizeUserName(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" || len(v) > scimMaxUserName {
		return "", invalid("userName es obligatorio y admite hasta %d caracteres.", scimMaxUserName)
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return "", invalid("userName no admite caracteres de control.")
		}
	}
	return v, nil
}

func normalizeEmail(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	at := strings.IndexByte(v, '@')
	if len(v) > scimMaxUserName || at < 1 || at == len(v)-1 || strings.ContainsAny(v, " \t\r\n<>,;") {
		return "", invalid("«%s» no parece un correo.", v)
	}
	return v, nil
}

func normalizeDisplayName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if len(v) > scimMaxName {
		return "", invalid("El nombre admite hasta %d caracteres.", scimMaxName)
	}
	return v, nil
}

func normalizeExternalID(v string) (string, error) {
	v = strings.TrimSpace(v)
	if len(v) > 255 {
		return "", invalid("externalId admite hasta 255 caracteres.")
	}
	return v, nil
}

// scimHandleBase saca un nombre de cuenta posible de un userName (la parte local de un correo).
func scimHandleBase(userName string) string {
	local := userName
	if i := strings.IndexByte(local, '@'); i > 0 {
		local = local[:i]
	}
	var b strings.Builder
	dash := true
	for _, r := range strings.ToLower(local) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			dash = false
		case !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	h := strings.Trim(b.String(), "-")
	if len(h) > 30 {
		h = strings.Trim(h[:30], "-")
	}
	if len(h) < 2 || Impersonates(h) { // «soporte-2» seguiría siéndolo
		h = "usuario"
	}
	return h
}

// errHandleRace: otra alta creó la cuenta con el nombre elegido antes de que esta la guardara.
var errHandleRace = errors.New("otra alta tomó ese nombre de cuenta")

func uniqueScimHandle(ctx context.Context, q *store.Queries, userName string) (string, error) {
	base := scimHandleBase(userName)
	for i := 1; i < 200; i++ {
		h := base
		if i > 1 {
			h = base + "-" + strconv.Itoa(i)
		}
		if err := CheckNewHandle(ctx, q, h); err == nil {
			return h, nil
		} else if KindOf(err) == 0 {
			return "", err
		}
	}
	return "", conflict("No se encontró un nombre de cuenta libre para «%s».", userName)
}

// ScimCreateUser da de alta a una persona. Si ya hay una cuenta con ese correo la enlaza; si SCIM ya conocía ese userName o
// ese externalId, es un conflicto (409), como pide el RFC. Sin «active», nace activa y con el rol por defecto del token.
func (s *Service) ScimCreateUser(ctx context.Context, p ScimPrincipal, in ScimUserInput) (ScimUser, error) {
	if in.UserName == nil {
		return ScimUser{}, invalid("userName es obligatorio.")
	}
	userName, err := normalizeUserName(*in.UserName)
	if err != nil {
		return ScimUser{}, err
	}
	email := ""
	switch {
	case in.Email != nil:
		email, err = normalizeEmail(*in.Email)
	case strings.Contains(userName, "@"):
		email, err = normalizeEmail(userName)
	}
	if err != nil {
		return ScimUser{}, err
	}
	display := userName
	if in.DisplayName != nil {
		if d, err := normalizeDisplayName(*in.DisplayName); err != nil {
			return ScimUser{}, err
		} else if d != "" {
			display = d
		}
	}
	external := ""
	if in.ExternalID != nil {
		if external, err = normalizeExternalID(*in.ExternalID); err != nil {
			return ScimUser{}, err
		}
	}
	role := p.DefaultRole
	if in.Role != nil {
		r, err := scimRole(*in.Role, false)
		if err != nil {
			return ScimUser{}, err
		}
		if r != "" {
			role = r
		}
	}
	active := in.Active == nil || *in.Active

	var out ScimUser
	var gone []uuid.UUID // runners que hay que avisar a jigd
	var refused error    // rechazo que se contesta después de confirmar la baja
	create := func(ctx context.Context, q *store.Queries) error {
		// Un alta desactivada que se rechaza sigue diciendo que esa persona está de baja: se recuerda y, si no lo estaba ya, se
		// anulan los enlaces sin usar. El proveedor reintenta el alta: repetirla no toca los creados después.
		refuse := func(why error) error {
			if active {
				return why
			}
			refused = why
			var marked int64
			for _, address := range []string{userName, email} {
				n, err := q.ScimMarcarBaja(ctx, store.ScimMarcarBajaParams{OrgID: p.Org.ID, UserName: address})
				if err != nil {
					return err
				}
				marked += n
			}
			if marked == 0 {
				return nil
			}
			annulled, err := q.ScimAnularInvitaciones(ctx, p.Org.ID)
			if err != nil {
				return err
			}
			for _, address := range []string{userName, email} {
				n, err := q.RevokeMemberInvitesByEmail(ctx, store.RevokeMemberInvitesByEmailParams{OrgID: p.Org.ID, Email: address})
				if err != nil {
					return err
				}
				annulled += n
			}
			return audit.Write(ctx, q, p.event(audit.ScimUserDeactivate, "user", userName, map[string]any{
				"user_name": userName, "activo": false, "alta_rechazada": true, "invitaciones_anuladas": annulled}))
		}
		var target store.ScimListUsersRow
		found, createdNew := false, false
		// Enlazar una cuenta que ya existe y no es miembro exige un correo de un dominio comprobado por la organización: sin eso, la
		// persona entra por invitación, que acepta ella.
		verified, err := scimVerifiedEmail(ctx, q, p.Org.ID, email)
		if err != nil {
			return err
		}
		taken := false // hay una cuenta con ese correo que no se puede enlazar
		// 1. Un userName que SCIM ya enlazó, o un miembro cuyo correo o nombre de cuenta es ese userName.
		rows, err := q.ScimListUsers(ctx, store.ScimListUsersParams{OrgID: p.Org.ID, UserName: &userName, Lim: 2})
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			if rows[0].Linked {
				return conflict("Ya existe un usuario con userName «%s».", userName)
			}
			target, found = rows[0], true
		}
		// 2. Un externalId que ya está en uso.
		if external != "" {
			rows, err := q.ScimListUsers(ctx, store.ScimListUsersParams{OrgID: p.Org.ID, ExternalID: &external, Lim: 1})
			if err != nil {
				return err
			}
			if len(rows) > 0 {
				return conflict("Ya existe un usuario con externalId «%s».", external)
			}
		}
		// 3. Una cuenta de la instalación con ese correo: se enlaza.
		if !found && email != "" {
			u, err := q.ScimFindUserByEmail(ctx, email)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err == nil {
				if rows, err := q.ScimListUsers(ctx, store.ScimListUsersParams{OrgID: p.Org.ID, OnlyID: &u.ID, Lim: 1}); err != nil {
					return err
				} else if len(rows) > 0 {
					if rows[0].Linked {
						return conflict("Ya existe un usuario con el correo «%s».", email)
					}
					target, found = rows[0], true
				} else if left, err := q.LeftOrgBySelf(ctx, store.LeftOrgBySelfParams{OrgID: p.Org.ID, UserID: u.ID}); err != nil {
					return err
				} else if verified && !left {
					target = store.ScimListUsersRow{ID: u.ID, Handle: u.Handle, DisplayName: u.DisplayName, Email: u.Email, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt, DisabledAt: u.DisabledAt}
					found = true
				} else {
					taken = true
				}
			}
		}
		// 4. Nada que enlazar: cuenta nueva.
		if !found {
			if authz.DiskFull() {
				return refuse(forbidden(authz.DiskFullMessage))
			}
			// Quien no es de la administración recibe lo mismo haya o no una cuenta con ese correo: el directorio no sirve para averiguarlo.
			if taken || !(p.Admin || verified) {
				return refuse(forbidden(scimForeignEmail))
			}
			if !p.Admin {
				// Una cuenta nacida desactivada no ocupa plaza del plan: sería crear cuentas sin límite.
				if !active {
					return refuse(forbidden("SCIM no crea cuentas desactivadas: dala de alta activa o invita a la persona."))
				}
				if s.NewDirectoryAccount == nil {
					return forbidden("Esta instalación no admite cuentas nuevas desde el directorio de una organización.")
				}
				if err := s.NewDirectoryAccount(ctx, q, p.Org.ID, p.CreatedBy, p.IP); err != nil {
					return err
				}
			}
			handle, err := uniqueScimHandle(ctx, q, userName)
			if err != nil {
				return err
			}
			u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: display})
			if isUnique(err) {
				return errHandleRace
			}
			if err != nil {
				return err
			}
			if email != "" {
				if err := q.SetUserEmail(ctx, store.SetUserEmailParams{ID: u.ID, Email: &email}); err != nil {
					return err
				}
			}
			target = store.ScimListUsersRow{ID: u.ID, Handle: u.Handle, DisplayName: display, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt}
			createdNew = true
		}
		if target.DisabledAt.Valid {
			return conflict("Esa cuenta está desactivada por el administrador de la instalación.")
		}
		stored := (*string)(nil)
		detail := map[string]any{"user_name": userName, "external_id": external, "vinculada": !createdNew, "activo": active, "rol": role}
		if !active {
			if target.MemberRole == string(authz.RoleOwner) {
				return forbidden("SCIM no puede desactivar a un dueño de la organización.")
			}
			// Un alta desactivada es siempre una baja nueva: SCIM no la conocía.
			counts, _, err := s.scimDeactivate(ctx, q, p, target.ID, userName, target.MemberRole != "", true, &gone)
			if err != nil {
				return err
			}
			maps.Copy(detail, counts)
		}
		switch {
		case target.MemberRole != "" && !active:
			r := target.MemberRole
			stored = &r
		case target.MemberRole == "" && active:
			if err := RefuseVetoed(ctx, q, p.Org.ID, target.ID); err != nil {
				return err
			}
			if err := s.Quota.Check(ctx, q, p.Org.ID, quota.Members, 1); err != nil {
				return AsQuotaError(err)
			}
			if s.EnterpriseAdminOnly && !createdNew { // la cuenta ya existía: entrar lo acepta ella
				r := string(role)
				stored = &r
				inv, _, err := s.invite(ctx, q, newInvite{org: p.Org.ID, user: store.User{ID: target.ID, Handle: target.Handle}, role: role, by: p.CreatedBy, directory: true})
				if err != nil {
					return err
				}
				if inv.ID != uuid.Nil { // quien rechazó hace poco se queda sin ella
					detail["invitada"] = true
				}
			} else if err := miembros.Poner(ctx, q, store.UpsertOrgMemberParams{OrgID: p.Org.ID, UserID: target.ID, Role: string(role)}); err != nil {
				return err
			}
		case target.MemberRole == "":
			r := string(role)
			stored = &r
		}
		if active {
			if err := q.ScimLevantarBaja(ctx, store.ScimLevantarBajaParams{OrgID: p.Org.ID, UserID: target.ID, UserName: userName}); err != nil {
				return err
			}
		}
		if err := q.ScimUpsertUserLink(ctx, store.ScimUpsertUserLinkParams{OrgID: p.Org.ID, UserID: &target.ID, ExternalID: optText(external), UserName: &userName,
			Active: active, StoredRole: stored, ScimCreated: createdNew}); err != nil {
			return err
		}
		if err := audit.Write(ctx, q, p.event(audit.ScimUserCreate, "user", target.Handle, detail)); err != nil {
			return err
		}
		r, err := scimLoadUser(ctx, q, p.Org.ID, target.ID)
		out = scimUserOf(r)
		return err
	}
	// Dos altas a la vez pueden elegir el mismo nombre de cuenta: la que pierde se repite entera y elige el siguiente.
	for try := 0; try < 5; try++ {
		if err = s.scimLocked(ctx, p, true, nil, create); !errors.Is(err, errHandleRace) {
			break
		}
	}
	if errors.Is(err, errHandleRace) {
		return ScimUser{}, conflict("No se pudo elegir un nombre de cuenta para «%s». Vuelve a intentarlo.", userName)
	}
	if isUnique(err) {
		return ScimUser{}, conflict("Ya existe un usuario con ese userName o externalId.")
	}
	if err == nil {
		s.NotifyRevokedRunners(ctx, gone, "desactivada por el proveedor de identidad")
	}
	QuotaRejected(ctx, s.q, err, p.event("", "org", p.Org.Slug, nil))
	if err == nil && refused != nil {
		return ScimUser{}, refused
	}
	return out, err
}

// ScimUpdateUser aplica un PUT o un PATCH ya interpretado. Lo que no se menciona no cambia.
func (s *Service) ScimUpdateUser(ctx context.Context, p ScimPrincipal, id uuid.UUID, in ScimUserInput) (ScimUser, error) {
	var out ScimUser
	var gone []uuid.UUID // runners que hay que avisar a jigd
	// Antes de abrir la transacción: mira todas las organizaciones, y pedir otra conexión con ella abierta cuelga todo con el
	// pool lleno.
	var elsewhere int32
	if !p.Admin && (in.DisplayName != nil || in.Email != nil) {
		var err error
		if elsewhere, err = s.q.CountOtherOrgMemberships(rls.Maintenance(ctx, "scim: saber si la cuenta es de otra organización"),
			store.CountOtherOrgMembershipsParams{UserID: id, OrgID: p.Org.ID}); err != nil {
			return out, err
		}
	}
	// La baja que pide el proveedor se aplica entera aunque la persona ya no sea miembro.
	baja := in.Active != nil && !*in.Active
	var to []uuid.UUID // si no es una baja, puede dar acceso: a quien sacan mientras tanto no se le devuelve
	if !baja {
		to = []uuid.UUID{id}
	}
	err := s.scimLocked(ctx, p, false, to, func(ctx context.Context, q *store.Queries) error {
		row, err := scimLoadUser(ctx, q, p.Org.ID, id)
		if err != nil {
			return err
		}
		cur := scimUserOf(row)
		isOwner := row.MemberRole == string(authz.RoleOwner)
		member := row.MemberRole != ""

		wantRole, err := roleOrKeep(in.Role, isOwner)
		if err != nil {
			return err
		}
		wantActive := member
		if in.Active != nil {
			wantActive = *in.Active
		}
		if isOwner && (!wantActive || (wantRole != "" && string(wantRole) != row.MemberRole)) {
			return forbidden("SCIM no puede desactivar ni cambiar el rol de un dueño de la organización.")
		}
		userName := cur.UserName
		if in.UserName != nil {
			if userName, err = normalizeUserName(*in.UserName); err != nil {
				return err
			}
		}
		external := cur.ExternalID
		if in.ExternalID != nil {
			if external, err = normalizeExternalID(*in.ExternalID); err != nil {
				return err
			}
		}
		// Nombre y correo: solo de las cuentas que SCIM creó.
		changed := map[string]any{}
		// El de la organización de una persona cualquiera deja de tocar la cuenta en cuanto esta es de algo más que de ella.
		// Y solo mientras siga siendo miembro: si salió, su nombre y sus avisos ya no los lleva nadie de fuera.
		owned := row.ScimCreated && member && elsewhere == 0
		if owned {
			if in.DisplayName != nil {
				d, err := normalizeDisplayName(*in.DisplayName)
				if err != nil {
					return err
				}
				if d != "" && d != row.DisplayName {
					if err := q.ScimSetDisplayName(ctx, store.ScimSetDisplayNameParams{ID: id, DisplayName: d}); err != nil {
						return err
					}
					changed["nombre"] = true
				}
			}
			if in.Email != nil {
				e, err := normalizeEmail(*in.Email)
				if err != nil {
					return err
				}
				if e != "" && !strings.EqualFold(e, cur.Email) {
					if verified, err := scimVerifiedEmail(ctx, q, p.Org.ID, e); err != nil {
						return err
					} else if !verified && !p.Admin {
						return forbidden(scimForeignEmail)
					}
					if err := q.SetUserEmail(ctx, store.SetUserEmailParams{ID: id, Email: &e}); err != nil {
						return err
					}
					ev := p.event(audit.AccountEmailChanged, "", "", map[string]any{"origen": "directorio", "organización": p.Org.Slug, "nueva": notify.MaskEmail(e)})
					if err := notify.RecordEmailChange(ctx, q, ev, id, row.Handle, cur.Email, e); err != nil {
						return err
					}
					changed["correo"] = true
				}
			}
		}
		if userName != cur.UserName {
			changed["user_name"] = userName
		}
		if external != cur.ExternalID {
			changed["external_id"] = external
		}

		var stored *string
		action := audit.ScimUserUpdate
		// Lo que queda en el enlace: sin «active» en la petición, quien no es miembro conserva lo que tenía.
		linkActive := wantActive
		if in.Active == nil && !member {
			linkActive = row.LinkActive
		}
		switch {
		case baja:
			// Pasa a inactiva: es miembro, o el enlace aún la daba por activa.
			turning := member || !row.Linked || row.LinkActive
			counts, cut, err := s.scimDeactivate(ctx, q, p, id, userName, member, turning, &gone)
			if err != nil {
				return err
			}
			if member {
				r := row.MemberRole
				stored = &r
			} else {
				stored = row.StoredRole
				if wantRole != "" {
					r := string(wantRole)
					stored = &r
				}
			}
			// Repetirla sin nada que cortar no escribe en la auditoría.
			if turning || cut {
				action = audit.ScimUserDeactivate
				maps.Copy(changed, counts)
			}
		case !member && wantActive:
			if row.DisabledAt.Valid {
				return invalid("Esa cuenta está desactivada por el administrador de la instalación: SCIM no puede reactivarla.")
			}
			if err := RefuseVetoed(ctx, q, p.Org.ID, id); err != nil {
				return err
			}
			// A quien salió por su cuenta no la devuelve el directorio (las cuentas que él creó sí son suyas).
			if row.LeftBySelf && !row.ScimCreated {
				return forbidden("Esa persona salió de la organización por su cuenta: para volver, invítala.")
			}
			// Volver a sumar una cuenta que no creó el directorio es lo mismo que enlazarla.
			if !row.ScimCreated {
				if verified, err := scimVerifiedEmail(ctx, q, p.Org.ID, cur.Email); err != nil {
					return err
				} else if !verified {
					return forbidden(scimForeignEmail)
				}
			}
			role := wantRole
			if role == "" && row.StoredRole != nil {
				role = authz.Role(*row.StoredRole)
			}
			if role == "" {
				role = p.DefaultRole
			}
			if err := s.Quota.Check(ctx, q, p.Org.ID, quota.Members, 1); err != nil {
				return AsQuotaError(err)
			}
			if s.EnterpriseAdminOnly && (!row.ScimCreated || row.LeftBySelf) {
				r := string(role)
				stored = &r
				_, created, err := s.invite(ctx, q, newInvite{org: p.Org.ID, user: store.User{ID: id, Handle: row.Handle}, role: role, by: p.CreatedBy, directory: true})
				if err != nil {
					return err
				}
				if created {
					changed["invitada"] = true
				}
				if created || row.StoredRole == nil || *row.StoredRole != r { // sin cambio que contar no se guardaría el rol
					changed["rol"] = role
				}
				break
			}
			if err := miembros.Poner(ctx, q, store.UpsertOrgMemberParams{OrgID: p.Org.ID, UserID: id, Role: string(role)}); err != nil {
				return err
			}
			changed["activo"] = true
			changed["rol"] = role
		case member && wantRole != "" && string(wantRole) != row.MemberRole:
			if err := miembros.Poner(ctx, q, store.UpsertOrgMemberParams{OrgID: p.Org.ID, UserID: id, Role: string(wantRole)}); err != nil {
				return err
			}
			changed["rol_antes"], changed["rol"] = row.MemberRole, wantRole
		case !member && !wantActive:
			stored = row.StoredRole
			if wantRole != "" {
				r := string(wantRole)
				stored = &r
				if err := q.SetDirectoryInviteRole(ctx, store.SetDirectoryInviteRoleParams{OrgID: p.Org.ID, UserID: id, Role: r}); err != nil {
					return err
				}
				if row.LinkActive && (row.StoredRole == nil || *row.StoredRole != r) { // invitada: su rol también se guarda
					changed["rol"] = r
				}
			}
		}
		if in.Active != nil && *in.Active {
			if err := q.ScimLevantarBaja(ctx, store.ScimLevantarBajaParams{OrgID: p.Org.ID, UserID: id, UserName: userName}); err != nil {
				return err
			}
		}
		if len(changed) == 0 && row.Linked && (action == audit.ScimUserUpdate) {
			out = cur // nada cambió: no se escribe ni se audita
			return nil
		}
		if err := q.ScimUpsertUserLink(ctx, store.ScimUpsertUserLinkParams{OrgID: p.Org.ID, UserID: &id, ExternalID: optText(external), UserName: &userName,
			Active: linkActive, StoredRole: stored, ScimCreated: row.ScimCreated}); err != nil {
			return err
		}
		if len(changed) > 0 || action != audit.ScimUserUpdate {
			if err := audit.Write(ctx, q, p.event(action, "user", row.Handle, changed)); err != nil {
				return err
			}
		}
		r, err := scimLoadUser(ctx, q, p.Org.ID, id)
		out = scimUserOf(r)
		return err
	})
	if isUnique(err) {
		return ScimUser{}, conflict("Ya existe un usuario con ese userName o externalId.")
	}
	if err == nil {
		s.NotifyRevokedRunners(ctx, gone, "desactivada por el proveedor de identidad")
	}
	QuotaRejected(ctx, s.q, err, p.event("", "org", p.Org.Slug, nil))
	return out, err
}

func roleOrKeep(v *string, isOwner bool) (authz.Role, error) {
	if v == nil {
		return "", nil
	}
	return scimRole(*v, isOwner)
}

const scimForeignEmail = "SCIM solo puede dar de alta o enlazar correos de un dominio que esta organización tenga verificado. A otra persona, invítala: es ella quien acepta."

// scimVerifiedEmail dice si el correo es de un dominio que la organización tiene verificado.
func scimVerifiedEmail(ctx context.Context, q *store.Queries, org uuid.UUID, email string) (bool, error) {
	domain, err := sso.DomainOf(email)
	if err != nil {
		return false, nil
	}
	verified, err := q.ListVerifiedOrgDomains(ctx, org)
	if err != nil {
		return false, err
	}
	return contains(verified, domain), nil
}

// scimDeactivate aplica una baja, sea o no miembro todavía: quita lo que la persona tenga en esta organización como
// RemoveMember (RevokeAccess) y deja la marca que sobrevive a borrar la cuenta. Al pasar a inactiva (turning) anula además los
// enlaces de invitación sin usar; repetir la baja no toca los que se crearon después. SCIM
// solo actúa sobre su organización, nunca sobre la cuenta: sus sesiones, lo suyo en otras partes y lo que escribió no se tocan.
// Quien llama ya tiene el cerrojo de la organización. Los runners revocados se añaden a `runners` para avisar a jigd después, y
// el booleano dice si había algo que cortar.
func (s *Service) scimDeactivate(ctx context.Context, q *store.Queries, p ScimPrincipal, id uuid.UUID, userName string, member, turning bool, runners *[]uuid.UUID) (map[string]any, bool, error) {
	if member {
		// Era miembro: lo que hubiera de una salida anterior por su cuenta ya no cuenta.
		if err := q.SetOrgLeftBySelf(ctx, store.SetOrgLeftBySelfParams{OrgID: p.Org.ID, UserID: id}); err != nil {
			return nil, false, err
		}
	}
	const reason = "desactivada por el proveedor de identidad"
	// Antes de cortar y sacar: después la base ya las habría anulado y no se contarían.
	named, err := q.RevokeMemberInvitesOfUser(ctx, store.RevokeMemberInvitesOfUserParams{OrgID: p.Org.ID, UserID: id})
	if err != nil {
		return nil, false, err
	}
	old, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: p.Org.ID, UserID: id})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, err
	}
	wasOwner := old == string(authz.RoleOwner)
	cut, err := expel(ctx, q, Cut{User: id, Org: &p.Org.ID, Reason: reason})
	if err != nil {
		return nil, false, err
	}
	cut.Invitations += named
	if err := q.DeletePendingTeamsOfUser(ctx, store.DeletePendingTeamsOfUserParams{OrgID: p.Org.ID, UserID: id}); err != nil {
		return nil, false, err
	}
	if turning {
		annulled, err := q.ScimAnularInvitaciones(ctx, p.Org.ID)
		if err != nil {
			return nil, false, err
		}
		cut.Invitations += annulled
	}
	if _, err := q.ScimMarcarBaja(ctx, store.ScimMarcarBajaParams{OrgID: p.Org.ID, UserID: id, UserName: userName}); err != nil {
		return nil, false, err
	}
	// Sin pertenencia ni nada que cortar (la baja repetida) no hay de qué avisar.
	if cut.tells(false, wasOwner) {
		u, err := q.GetUser(ctx, id)
		if err != nil {
			return nil, false, err
		}
		if err := noticeCut(ctx, q, p.Org, u.Handle, false, wasOwner, cut); err != nil {
			return nil, false, err
		}
	}
	*runners = append(*runners, cut.Runners...)
	out := cut.detail(map[string]any{"activo": false})
	out["accesos_a_proyectos_quitados"] = cut.ProjectRoles
	did := len(cut.Runners) > 0 || cut.Sessions+cut.Tokens+cut.Grants+cut.Invitations+cut.ScimTokens+cut.ProjectRoles+cut.CIPolicies > 0
	return out, did, nil
}

// ScimDeactivateUser es el DELETE de SCIM: desactiva la pertenencia, no borra la cuenta. Repetirlo no falla.
func (s *Service) ScimDeactivateUser(ctx context.Context, p ScimPrincipal, id uuid.UUID) error {
	off := false
	_, err := s.ScimUpdateUser(ctx, p, id, ScimUserInput{Active: &off})
	return err
}

// detailInt lee un número de la columna `detail` de un registro de auditoría.
func detailInt(detail []byte, key string) int {
	var m map[string]any
	if json.Unmarshal(detail, &m) != nil {
		return 0
	}
	n, _ := m[key].(float64)
	return int(n)
}

// detailString lee un texto de la columna `detail` de un registro de auditoría.
func detailString(detail []byte, key string) string {
	var m map[string]any
	if json.Unmarshal(detail, &m) != nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}
