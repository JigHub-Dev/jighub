package web

import "jighub/internal/tapado"

// taparFeed marca lo que parezca una clave en el texto de un feed, antes de escribirlo: sale fuera, lo lea quien lo lea. Los
// enlaces y los identificadores no se tocan.
func taparFeed(f *atomFeed) {
	f.Title, f.Subtitle = tapado.Texto(f.Title), tapado.Texto(f.Subtitle)
	for i := range f.Entries {
		e := &f.Entries[i]
		e.Title, e.Summary, e.Content.Body = tapado.Texto(e.Title), tapado.Texto(e.Summary), tapado.Texto(e.Content.Body)
	}
}
