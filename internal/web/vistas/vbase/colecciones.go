package vbase

// CollectionVM es una colección en una lista.
type CollectionVM struct {
	Href, Title, Description string
	Owner, OwnerHref         string
	N                        int
	Empty                    bool // sin proyectos que mostrar (solo la ven quienes la curan)
}
