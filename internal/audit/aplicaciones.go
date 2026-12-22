package audit

// Acciones del directorio de aplicaciones (internal/oauthsrv/directorio.go). Los nombres son estables.
const (
	AppListingSubmitted = "app.listing.submitted"   // pidió publicar la ficha
	AppListingApproved  = "app.listing.approved"    // la administración la aprobó
	AppListingRejected  = "app.listing.rejected"    // la administración no la aprobó
	AppListingHidden    = "app.listing.unpublished" // quien la hizo la sacó del directorio
	AppWithdrawn        = "app.withdrawn"           // retirada de toda la instalación
	AppRestored         = "app.restored"
	AppInstalled        = "app.installed"
	AppUninstalled      = "app.uninstalled"
)
