package community

// Las consultas que leen los proyectos, para comparar con ellas lo que sale de las tablas guardadas.
var (
	GalleryQueried       = (*Service).galleryQueried
	GalleryTopicsQueried = (*Service).galleryTopicsQueried
)
