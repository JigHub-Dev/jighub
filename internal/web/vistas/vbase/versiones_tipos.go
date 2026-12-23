package vbase

func RelAssetHref(base, tag, name string) string {
	return base + "/" + tag + "/descargar/" + name
}
