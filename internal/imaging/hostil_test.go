package imaging

import "testing"

func FuzzInspect(f *testing.F) {
	f.Add([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR\xff\xff\xff\xff\xff\xff\xff\xff\x08\x06\x00\x00\x00\x00\x00\x00\x00"))
	f.Add([]byte("\xff\xd8\xff\xc0\x00\x11\x08\xff\xff\xff\xff\x03\x01\x44\x00\x02\x11\x01\x03\x11\x01\xff\xd9"))
	f.Add([]byte("\xff\xd8\xff\xe1\x00\x10Exif\x00\x00II\x2a\x00\xff\xff\xff\xff\xff\xd9"))
	f.Add([]byte("RIFF\x00\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x00\x00\x00\x00\xff\xff\xff\xff\xff\xffEXIF\xff\xff\xff\xff"))
	f.Add([]byte("GIF89a\xff\xff\xff\xff\x00\x00\x00"))
	f.Fuzz(func(t *testing.T, data []byte) {
		lim := Limits{MaxSide: 8000, MaxPixels: 30_000_000, Output: 400 * 400, WebPGIF: true}
		h, err := Inspect(data, lim)
		if err == nil && (h.Width > lim.MaxSide || h.Height > lim.MaxSide || int64(h.Width)*int64(h.Height) > lim.MaxPixels || h.Cost < 0) {
			t.Fatalf("admitida fuera de tope: %+v", h)
		}
	})
}
