package wiki

// Carpetas sin tabla: un título «carpeta / nombre» (o «carpeta / otra / nombre») va en esa carpeta. La barra lleva un espacio a
// cada lado, así «CI/CD» sigue siendo un nombre.

import (
	"cmp"
	"slices"
	"strings"
)

const folderSep = " / "

// SplitFolder parte un título en su carpeta (vacía si no tiene) y su nombre.
func SplitFolder(title string) (folder, name string) {
	i := strings.LastIndex(title, folderSep)
	if i < 0 {
		return "", title
	}
	return title[:i], title[i+len(folderSep):]
}

// PageName es el título sin su carpeta.
func PageName(title string) string {
	_, name := SplitFolder(title)
	return name
}

// UnderFolder dice si el título está en folder o en una de sus subcarpetas, sin distinguir mayúsculas.
func UnderFolder(title, folder string) bool {
	return strings.HasPrefix(strings.ToLower(title), strings.ToLower(strings.TrimSpace(folder))+folderSep)
}

// FolderGroup son las páginas de una carpeta.
type FolderGroup struct {
	Folder string
	Pages  []Item
}

// ByFolder reparte las páginas en carpetas: primero las sueltas y después cada carpeta por su nombre. Dentro, como venían.
// Una fijada va con las sueltas, que son las primeras, esté en la carpeta que esté.
func ByFolder(items []Item) []FolderGroup {
	var out []FolderGroup
	at := map[string]int{}
	for _, it := range items {
		folder := ""
		if !it.Pinned {
			folder, _ = SplitFolder(it.Title)
		}
		i, ok := at[folder]
		if !ok {
			i = len(out)
			at[folder] = i
			out = append(out, FolderGroup{Folder: folder})
		}
		out[i].Pages = append(out[i].Pages, it)
	}
	slices.SortStableFunc(out, func(a, b FolderGroup) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Folder), strings.ToLower(b.Folder)), strings.Compare(a.Folder, b.Folder))
	})
	return out
}
