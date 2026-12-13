package tools

import (
	"bytes"
	"image"
	"image/png"
	"testing"
)

func TestLoadImageBytes(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	image, err := LoadImageBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if image.MIMEType != "image/png" || image.Data == "" {
		t.Fatalf("image = %+v", image)
	}
	if _, err := LoadImageBytes([]byte("not an image")); err == nil {
		t.Fatal("expected error for invalid data")
	}
}
