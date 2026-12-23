package vbase

import (
	"strconv"
)

// landBase es la ruta del proyecto de un land o de un issue: el de la página si `slug` está vacío, o el de otro proyecto de la
// organización.
func LandBase(ref *ProjectRef, slug string) string {
	if slug == "" {
		return ref.Base()
	}
	return "/" + ref.Org.Slug + "/" + slug
}

// landLabel es cómo se escribe un land desde la página: `@12`, o `otro@12` si es de otro proyecto.
func LandLabel(slug string, tx uint64) string { return slug + "@" + strconv.FormatUint(tx, 10) }

// landHref es la dirección del land `tx` de ese proyecto.
func LandHref(ref *ProjectRef, slug string, tx uint64) string {
	return LandBase(ref, slug) + "/cambio/" + strconv.FormatUint(tx, 10)
}

// TransferTarget es un proyecto al que se puede transferir el issue.
type TransferTarget struct {
	Slug, Name, Visibility, JigdProject string
}
