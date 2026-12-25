package accounts

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/secretbox"
	"jighub/internal/sso"
	"jighub/internal/store"
)

// SSO SAML 2.0 por organización: conexión, metadatos del proveedor, claves del SP y su rotación. Comparte con OIDC la fila de
// `sso_connections`, los dominios verificados, la activación, la política «exigir SSO» y la auditoría (sso.go). La parte de red y
// de firma está en internal/sso (saml*.go); la entrada, en internal/auth.

// samlAAD es el dato asociado con el que se cifran las claves del SP: ata el cifrado a la conexión. Sirve igual para la clave
// actual y la siguiente (al activar la siguiente solo cambia de columna).
func samlAAD(id uuid.UUID) string { return "sso-saml:" + id.String() }

// SAMLInput es el formulario de una conexión SAML. Los datos del proveedor llegan de una de tres formas, por este orden: el XML
// de sus metadatos, la dirección de sus metadatos, o a mano (EntityID, SSOURL y Certs).
type SAMLInput struct {
	Name           string
	MetadataXML    string
	MetadataURL    string
	EntityID       string
	SSOURL         string
	Certs          string // PEM o base64, uno o varios
	AttrEmail      string
	AttrName       string
	AllowedDomains []string
	DefaultRole    authz.Role
	JIT            bool
	AcceptedAMR    string
	SessionHours   int
	SignRequests   bool
	IdPInitiated   bool
}

// SAMLProbe es lo que se leyó de los datos del proveedor, para enseñarlo antes de guardar.
type SAMLProbe struct {
	EntityID     string
	SSOURL       string
	Certs        []sso.IDPCert
	WantsSigned  bool // el proveedor pide peticiones firmadas
	MetadataURL  string
	FromMetadata bool
}

type idpData struct {
	EntityID    string
	SSOURL      string
	MetadataURL string
	Certs       []sso.IDPCert
	WantsSigned bool
	FromMeta    bool
}

// SAMLConfig abre las claves del SP de la conexión y arma lo que necesita internal/sso. ref es el identificador opaco (sso_ref) de la
// conexión: el entityID y el ACS del SP llevan el slug.
func (s *Service) SAMLConfig(conn store.SsoConnection, ref string) (sso.SAMLConfig, error) {
	d, err := s.ssoDeps()
	if err != nil {
		return sso.SAMLConfig{}, err
	}
	if conn.Protocol != "saml" {
		return sso.SAMLConfig{}, errors.New("la conexión no es SAML")
	}
	cfg := sso.SAMLConfig{IDPEntityID: conn.Issuer, SSOURL: conn.SamlSsoUrl, IDPCerts: conn.SamlIdpCerts, SPEntityID: sso.SPEntityID(d.BaseURL, ref),
		ACSURL: sso.SPACS(d.BaseURL, ref), SignRequests: conn.SamlSignRequests, AttrEmail: conn.SamlAttrEmail, AttrName: conn.SamlAttrName,
		AttrGroups: conn.GroupsAttr}
	open := func(sealed []byte, cert string) (*sso.SPKey, error) {
		der, err := secretbox.Open(d.MasterKey, samlAAD(conn.ID), sealed)
		if err != nil {
			return nil, errors.New("no pude abrir la clave del SP de la conexión: ¿cambió la clave maestra de la instalación? Prepara y activa un certificado nuevo en Seguridad")
		}
		k, err := sso.ParseSPKey(der, cert)
		if err != nil {
			return nil, err
		}
		return &k, nil
	}
	if cfg.Key, err = open(conn.SamlSpKeySealed, conn.SamlSpCert); err != nil {
		return sso.SAMLConfig{}, err
	}
	if conn.SamlSpNextCert != "" {
		if cfg.Next, err = open(conn.SamlSpNextKeySealed, conn.SamlSpNextCert); err != nil {
			return sso.SAMLConfig{}, err
		}
	}
	return cfg, nil
}

// currentMetadata rechaza los metadatos cuyo validUntil ya pasó: el proveedor dejó de responder por lo que dicen.
func (s *Service) currentMetadata(md sso.IDPMetadata) error {
	if md.ValidUntil.IsZero() || md.ValidUntil.After(s.now()) {
		return nil
	}
	return invalid("Esos metadatos caducaron el %s (validUntil): pide a tu proveedor unos vigentes.", md.ValidUntil.UTC().Format("02/01/2006"))
}

// resolveIDP lee los datos del proveedor (red incluida). No toca la base: se llama antes de abrir la transacción.
func (s *Service) resolveIDP(ctx context.Context, d *SSODeps, in SAMLInput) (idpData, error) {
	var out idpData
	switch {
	case strings.TrimSpace(in.MetadataXML) != "":
		md, err := sso.ParseIDPMetadata([]byte(in.MetadataXML))
		if err != nil {
			return out, invalid("%s", capitalize(err.Error())+".")
		}
		if err := s.currentMetadata(md); err != nil {
			return out, err
		}
		out = idpData{EntityID: md.EntityID, SSOURL: md.SSOURL, Certs: md.Certs, WantsSigned: md.WantsSigns, FromMeta: true}
	case strings.TrimSpace(in.MetadataURL) != "":
		raw := strings.TrimSpace(in.MetadataURL)
		fctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		md, err := d.Client.FetchIDPMetadata(fctx, raw)
		if err != nil {
			return out, invalid("%s", capitalize(err.Error())+".")
		}
		if err := s.currentMetadata(md); err != nil {
			return out, err
		}
		out = idpData{EntityID: md.EntityID, SSOURL: md.SSOURL, Certs: md.Certs, WantsSigned: md.WantsSigns, MetadataURL: raw, FromMeta: true}
	default:
		certs, err := sso.ParseCerts(in.Certs)
		if err != nil {
			return out, invalid("%s", capitalize(err.Error())+".")
		}
		out = idpData{EntityID: strings.TrimSpace(in.EntityID), SSOURL: strings.TrimSpace(in.SSOURL), Certs: certs}
	}
	switch {
	case out.EntityID == "":
		return out, invalid("Escribe el identificador del proveedor (entityID) o pega sus metadatos.")
	case len(out.EntityID) > 1024:
		return out, invalid("El identificador del proveedor (entityID) es demasiado largo.")
	case out.SSOURL == "":
		return out, invalid("Escribe la dirección de inicio de sesión del proveedor o pega sus metadatos.")
	case len(out.Certs) == 0:
		return out, invalid("Pega al menos un certificado de firma del proveedor (o sus metadatos).")
	}
	if err := d.Client.CheckSSOURL(out.SSOURL); err != nil {
		return out, invalid("%s", capitalize(err.Error())+".")
	}
	return out, nil
}

func certsB64(cs []sso.IDPCert) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.B64)
	}
	return out
}

// ProbeSAML lee los datos del proveedor sin guardar nada: dice qué entendió (entityID, dirección de inicio de sesión, certificados con
// su vencimiento). La prueba completa es una entrada de prueba con la conexión guardada en borrador.
func (s *Service) ProbeSAML(ctx context.Context, c Caller, org store.Organization, in SAMLInput) (SAMLProbe, error) {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return SAMLProbe{}, err
	}
	if err := s.enterprise(c); err != nil {
		return SAMLProbe{}, err
	}
	d, err := s.ssoDeps()
	if err != nil {
		return SAMLProbe{}, err
	}
	idp, rerr := s.resolveIDP(ctx, d, in)
	s.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: audit.SSOConnectionTested, ResourceKind: "sso_connection", ResourceID: org.Slug, IP: c.IP, Result: resultOf(rerr),
		Detail: map[string]any{"prueba": "metadatos SAML", "proveedor": idp.EntityID}}.By(c.Actor))
	if rerr != nil {
		return SAMLProbe{}, rerr
	}
	return SAMLProbe{EntityID: idp.EntityID, SSOURL: idp.SSOURL, Certs: idp.Certs, WantsSigned: idp.WantsSigned, MetadataURL: idp.MetadataURL, FromMetadata: idp.FromMeta}, nil
}

// SaveSAMLConnection crea la conexión SAML de la organización o cambia la que hay. Nace en borrador (hay que probarla antes de
// activarla) y con un par de claves del SP nuevo. El entityID del proveedor no cambia una vez creada (los NameID de otro
// proveedor podrían coincidir con los de personas ya vinculadas): para cambiar de proveedor se borra la conexión y se crea otra.
// Los certificados y la dirección de inicio de sesión sí pueden cambiar con la conexión activa (el proveedor rota los suyos),
// y entonces se vuelve a pedir una entrada de prueba para activar de nuevo.
func (s *Service) SaveSAMLConnection(ctx context.Context, c Caller, org store.Organization, in SAMLInput) (store.SsoConnection, error) {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return store.SsoConnection{}, err
	}
	if err := s.enterprise(c); err != nil {
		return store.SsoConnection{}, err
	}
	d, err := s.ssoDeps()
	if err != nil {
		return store.SsoConnection{}, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		in.Name = "Inicio de sesión único"
	}
	if len(in.Name) > 60 {
		return store.SsoConnection{}, invalid("El nombre de la conexión admite hasta 60 caracteres.")
	}
	in.AttrEmail, in.AttrName = strings.TrimSpace(in.AttrEmail), strings.TrimSpace(in.AttrName)
	if len(in.AttrEmail) > 256 || len(in.AttrName) > 256 {
		return store.SsoConnection{}, invalid("El nombre de un atributo admite hasta 256 caracteres.")
	}
	if !in.DefaultRole.Valid() || in.DefaultRole == authz.RoleOwner {
		return store.SsoConnection{}, invalid("El rol del alta automática puede ser lector, contribuidor o mantenedor; un dueño lo nombra otro dueño.")
	}
	if in.SessionHours == 0 {
		in.SessionHours = 168
	}
	if in.SessionHours < 1 || in.SessionHours > 720 {
		return store.SsoConnection{}, invalid("Una sesión SSO reciente dura entre 1 y 720 horas.")
	}
	amr, err := ParseAMR(in.AcceptedAMR)
	if err != nil {
		return store.SsoConnection{}, err
	}
	idp, err := s.resolveIDP(ctx, d, in)
	if err != nil {
		return store.SsoConnection{}, err
	}
	certs := certsB64(idp.Certs)

	var conn store.SsoConnection
	err = s.tx(ctx, &org.ID, func(q *store.Queries) error {
		verified, err := q.ListVerifiedOrgDomains(ctx, org.ID)
		if err != nil {
			return err
		}
		domains := make([]string, 0, len(in.AllowedDomains))
		for _, raw := range in.AllowedDomains {
			dom, err := sso.NormalizeDomain(raw)
			if err != nil {
				return invalid("%s", capitalize(err.Error())+".")
			}
			if !contains(verified, dom) {
				return invalid("El dominio %s no está verificado: verifícalo antes de admitirlo.", dom)
			}
			if !contains(domains, dom) {
				domains = append(domains, dom)
			}
		}
		cur, err := q.GetSSOConnectionOfOrg(ctx, org.ID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			id := uuid.New()
			k, err := sso.GenerateSPKey(org.SsoRef, time.Now())
			if err != nil {
				return err
			}
			der, err := k.PrivateDER()
			if err != nil {
				return err
			}
			sealed, err := secretbox.Seal(d.MasterKey, samlAAD(id), der)
			if err != nil {
				return err
			}
			if conn, err = q.CreateSAMLConnection(ctx, store.CreateSAMLConnectionParams{ID: id, OrgID: org.ID, Name: in.Name, Issuer: idp.EntityID, AllowedDomains: domains,
				DefaultRole: string(in.DefaultRole), JitEnabled: in.JIT, AcceptedAmr: nonNil(amr), SessionHours: int32(in.SessionHours), CreatedBy: &c.Actor.ID,
				SamlSsoUrl: idp.SSOURL, SamlIdpCerts: certs, SamlMetadataUrl: idp.MetadataURL, SamlAttrEmail: in.AttrEmail, SamlAttrName: in.AttrName,
				SamlSignRequests: in.SignRequests, SamlIdpInitiated: in.IdPInitiated, SamlSpKeySealed: sealed, SamlSpCert: k.CertB64(),
				SamlSpCertExpires: pgtype.Timestamptz{Time: k.Expires, Valid: true}}); err != nil {
				return err
			}
			if err := q.SetSAMLCertExpiry(ctx, store.SetSAMLCertExpiryParams{ID: conn.ID, Expires: pgtype.Timestamptz{Time: latestExpiry(idp.Certs), Valid: true}}); err != nil {
				return err
			}
			return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.SSOConnectionCreated, ResourceKind: "sso_connection", ResourceID: conn.ID.String(), IP: c.IP,
				Detail: map[string]any{"protocolo": "saml", "emisor": conn.Issuer, "dominios": domains, "rol": conn.DefaultRole, "huellas": fingerprints(idp.Certs),
					"firma_peticiones": in.SignRequests, "iniciada_por_el_proveedor": in.IdPInitiated}}.By(c.Actor))
		case err != nil:
			return err
		}
		if err := s.adminMade(ctx, q, cur.CreatedBy); err != nil {
			return err
		}
		if cur.Protocol != "saml" {
			return invalid("Esta organización ya tiene una conexión OIDC: bórrala para crear una SAML.")
		}
		if idp.EntityID != cur.Issuer {
			return invalid("El proveedor (entityID) no se cambia en una conexión: bórrala y crea otra. Las personas ya vinculadas tendrán que vincularse de nuevo.")
		}
		if cur.State == "active" && len(domains) == 0 {
			return invalid("Una conexión activa necesita al menos un dominio admitido.")
		}
		tested := cur.TestedAt
		changed := idp.SSOURL != cur.SamlSsoUrl || !slices.Equal(certs, cur.SamlIdpCerts) || in.AttrEmail != cur.SamlAttrEmail || in.AttrName != cur.SamlAttrName ||
			in.SignRequests != cur.SamlSignRequests || in.IdPInitiated != cur.SamlIdpInitiated
		if changed {
			tested = pgtype.Timestamptz{}
		}
		// Quien cambia a dónde se manda o quién firma responde desde ahora por la conexión (como en OIDC).
		if !c.Actor.Admin && (idp.SSOURL != cur.SamlSsoUrl || !slices.Equal(certs, cur.SamlIdpCerts)) {
			if err := q.SetSSOConnectionCreator(ctx, store.SetSSOConnectionCreatorParams{ID: cur.ID, CreatedBy: &c.Actor.ID}); err != nil {
				return err
			}
		}
		if conn, err = q.UpdateSAMLConnection(ctx, store.UpdateSAMLConnectionParams{ID: cur.ID, Name: in.Name, AllowedDomains: domains, DefaultRole: string(in.DefaultRole), JitEnabled: in.JIT,
			AcceptedAmr: nonNil(amr), SessionHours: int32(in.SessionHours), SamlSsoUrl: idp.SSOURL, SamlIdpCerts: certs, SamlMetadataUrl: idp.MetadataURL, SamlAttrEmail: in.AttrEmail,
			SamlAttrName: in.AttrName, SamlSignRequests: in.SignRequests, SamlIdpInitiated: in.IdPInitiated, TestedAt: tested}); err != nil {
			return err
		}
		if err := q.SetSAMLCertExpiry(ctx, store.SetSAMLCertExpiryParams{ID: cur.ID, Expires: pgtype.Timestamptz{Time: latestExpiry(idp.Certs), Valid: true}}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.SSOConnectionUpdated, ResourceKind: "sso_connection", ResourceID: conn.ID.String(), IP: c.IP,
			Detail: map[string]any{"protocolo": "saml", "configuracion_cambiada": changed, "dominios": domains, "rol": conn.DefaultRole, "alta_automatica": conn.JitEnabled, "amr": amr,
				"huellas": fingerprints(idp.Certs), "firma_peticiones": in.SignRequests, "iniciada_por_el_proveedor": in.IdPInitiated}}.By(c.Actor))
	})
	if isUnique(err) {
		return store.SsoConnection{}, conflict("Esta organización ya tiene una conexión SSO.")
	}
	return conn, err
}

func fingerprints(cs []sso.IDPCert) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.Fingerprint)
	}
	return out
}

// ---- rotación del certificado del SP ----

// samlConn corre fn sobre la conexión SAML de la organización con permiso de dueño.
func (s *Service) samlConn(ctx context.Context, c Caller, org store.Organization, fn func(q *store.Queries, conn store.SsoConnection) error) error {
	return s.ssoState(ctx, c, org, func(q *store.Queries, conn store.SsoConnection, _ store.Organization) error {
		if conn.Protocol != "saml" {
			return invalid("La conexión de esta organización no es SAML.")
		}
		return fn(q, conn)
	})
}

// PrepareSAMLKey genera el certificado siguiente del SP. Ya se publica en los metadatos (el proveedor puede cargarlo) pero todavía no
// firma ni se anuncia como el actual; ActivateSAMLKey lo pasa a actual cuando el proveedor ya lo tiene.
func (s *Service) PrepareSAMLKey(ctx context.Context, c Caller, org store.Organization) error {
	d, err := s.ssoDeps()
	if err != nil {
		return err
	}
	return s.samlConn(ctx, c, org, func(q *store.Queries, conn store.SsoConnection) error {
		if conn.SamlSpNextCert != "" {
			return invalid("Ya hay un certificado nuevo preparado: actívalo o descártalo antes de preparar otro.")
		}
		k, err := sso.GenerateSPKey(org.SsoRef, time.Now())
		if err != nil {
			return err
		}
		der, err := k.PrivateDER()
		if err != nil {
			return err
		}
		sealed, err := secretbox.Seal(d.MasterKey, samlAAD(conn.ID), der)
		if err != nil {
			return err
		}
		if err := q.SetSAMLNextKey(ctx, store.SetSAMLNextKeyParams{ID: conn.ID, Key: sealed, Cert: k.CertB64(), Expires: pgtype.Timestamptz{Time: k.Expires, Valid: true}}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.SSOSAMLKeyPrepared, ResourceKind: "sso_connection", ResourceID: conn.ID.String(), IP: c.IP,
			Detail: map[string]any{"huella": sso.Fingerprint(k.CertB64()), "vence": k.Expires.Format("2006-01-02")}}.By(c.Actor))
	})
}

// ActivateSAMLKey pasa el certificado siguiente a ser el actual. El anterior se descarta: lo que el proveedor cifre con él deja de abrirse.
func (s *Service) ActivateSAMLKey(ctx context.Context, c Caller, org store.Organization) error {
	return s.samlConn(ctx, c, org, func(q *store.Queries, conn store.SsoConnection) error {
		if conn.SamlSpNextCert == "" {
			return invalid("No hay un certificado nuevo preparado.")
		}
		n, err := q.PromoteSAMLNextKey(ctx, conn.ID)
		if err != nil {
			return err
		}
		if n == 0 {
			return invalid("No hay un certificado nuevo preparado.")
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.SSOSAMLKeyActivated, ResourceKind: "sso_connection", ResourceID: conn.ID.String(), IP: c.IP,
			Detail: map[string]any{"huella_nueva": sso.Fingerprint(conn.SamlSpNextCert), "huella_anterior": sso.Fingerprint(conn.SamlSpCert)}}.By(c.Actor))
	})
}

// DiscardSAMLKey descarta el certificado siguiente sin usarlo.
func (s *Service) DiscardSAMLKey(ctx context.Context, c Caller, org store.Organization) error {
	return s.samlConn(ctx, c, org, func(q *store.Queries, conn store.SsoConnection) error {
		if conn.SamlSpNextCert == "" {
			return nil
		}
		if err := q.DiscardSAMLNextKey(ctx, conn.ID); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.SSOSAMLKeyDiscarded, ResourceKind: "sso_connection", ResourceID: conn.ID.String(), IP: c.IP,
			Detail: map[string]any{"huella": sso.Fingerprint(conn.SamlSpNextCert)}}.By(c.Actor))
	})
}
