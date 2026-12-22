package releases

import (
	"context"
	"io"

	"jighub/internal/store"
	"jighub/internal/trunks"
)

// AddAttachmentLimits sube un adjunto con topes chicos, para probar los límites sin mover cientos de MiB.
func (s *Service) AddAttachmentLimits(ctx context.Context, p store.Project, rel Release, who trunks.Actor, name string, r io.Reader, file, total, count int64) (Attachment, error) {
	return s.addAttachment(ctx, p, rel, who, name, r, attachmentLimits{file, total, count})
}

// ReplaceAttachmentLimits es ReplaceAttachment con topes chicos.
func (s *Service) ReplaceAttachmentLimits(ctx context.Context, p store.Project, rel Release, who trunks.Actor, name string, r io.Reader, file, total, count int64) (Attachment, error) {
	return s.putAttachment(ctx, p, rel, who, name, r, attachmentLimits{file, total, count}, true)
}

// Dir es la carpeta de datos del servicio.
func (s *Service) Dir() string { return s.dir }
