package tools

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testBMPHeader() []byte {
	data := make([]byte, 54)
	copy(data, "BM")
	binary.LittleEndian.PutUint32(data[2:], 100)
	binary.LittleEndian.PutUint32(data[10:], 54)
	binary.LittleEndian.PutUint32(data[14:], 40)
	return data
}

func TestDetectImageMimeType(t *testing.T) {
	pngData := testPNG(t, 2, 2)

	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	var jpegBuf bytes.Buffer
	if err := jpeg.Encode(&jpegBuf, img, nil); err != nil {
		t.Fatal(err)
	}
	var gifBuf bytes.Buffer
	if err := gif.Encode(&gifBuf, image.NewPaletted(image.Rect(0, 0, 2, 2), palette.Plan9), nil); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"png", pngData, "image/png"},
		{"jpeg", jpegBuf.Bytes(), "image/jpeg"},
		{"gif", gifBuf.Bytes(), "image/gif"},
		{"webp", []byte("RIFF\x00\x00\x00\x00WEBP"), "image/webp"},
		{"bmp", testBMPHeader(), "image/bmp"},
		{"text", []byte("hello"), ""},
	}
	for _, tc := range cases {
		if got := detectImageMimeType(tc.data); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestProcessImageSmallPNG(t *testing.T) {
	data := testPNG(t, 10, 10)
	out, err := processImage(data, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Data, data) {
		t.Fatal("small image should be returned unchanged")
	}
	if out.Width != 10 || out.Height != 10 || out.Resized {
		t.Fatalf("out = %+v", out)
	}
}

func TestProcessImageResizes(t *testing.T) {
	data := testPNG(t, 3000, 10)
	out, err := processImage(data, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if out.Width != 2000 || out.Height != 7 {
		t.Fatalf("size = %dx%d", out.Width, out.Height)
	}
	if !out.Resized || len(out.Hints) == 0 || !strings.Contains(out.Hints[0], "original 3000x10") {
		t.Fatalf("out = %+v", out)
	}
}

func TestProcessImageConvertsGIF(t *testing.T) {
	var buf bytes.Buffer
	if err := gif.Encode(&buf, image.NewPaletted(image.Rect(0, 0, 10, 10), palette.Plan9), nil); err != nil {
		t.Fatal(err)
	}
	out, err := processImage(buf.Bytes(), "image/gif")
	if err != nil {
		t.Fatal(err)
	}
	if out.MIMEType != "image/png" && out.MIMEType != "image/jpeg" {
		t.Fatalf("gif should be re-encoded, got %q", out.MIMEType)
	}
	if len(out.Data) == 0 {
		t.Fatal("empty image data")
	}
}

func TestIsAnimatedPNG(t *testing.T) {
	var animated bytes.Buffer
	animated.Write(pngSignature)
	binary.Write(&animated, binary.BigEndian, uint32(0))
	animated.WriteString("acTL")
	animated.Write([]byte{0, 0, 0, 0})
	if !isAnimatedPNG(animated.Bytes()) {
		t.Fatal("expected animated PNG")
	}

	var still bytes.Buffer
	still.Write(pngSignature)
	binary.Write(&still, binary.BigEndian, uint32(0))
	still.WriteString("IDAT")
	still.Write([]byte{0, 0, 0, 0})
	if isAnimatedPNG(still.Bytes()) {
		t.Fatal("expected static PNG")
	}
}
