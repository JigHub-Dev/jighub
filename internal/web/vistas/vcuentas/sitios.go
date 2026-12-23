package vcuentas

import (
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// SiteSettingsVM es la pestaña «Sitio».
type SiteSettingsVM struct {
	vbase.ProjectSettingsVM
	On, Blocked, Withdrawn, Public, Person bool
	BlockedReason, Folder, Mode, URL       string
	VerifyOn, NoStatus, NoIndex            bool
	Tip                                    uint64
	Published                              uint64 // el @N que se sirve; 0, ninguno
	FolderError                            string
	Preview, PreviewURL, PreviewError      string
	Label                                  string `json:"-"`
}

// AdminSiteRow es un sitio con su dirección.
type AdminSiteRow struct {
	store.ListProjectSitesRow
	URL string
}

// AdminSitesVM es /admin/sitios.
type AdminSitesVM struct {
	vbase.Page
	Rows []AdminSiteRow
	N    int
	More bool
}
