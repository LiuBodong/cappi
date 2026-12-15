package tools

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"math"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	MaxImageDimension = 2000
	MaxImageBase64    = 4718592 // 4.5 MiB，base64 之后的长度
	MaxImageFileBytes = 32 * 1024 * 1024
	// MaxImageSide 限制源图任一边长，MaxImagePixels 限制源图总像素数，
	// 防止压缩图片在解码阶段展开成几百 MB 的内存。
	MaxImageSide   = 12000
	MaxImagePixels = 50_000_000
)

var pngSignature = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}

type processedImage struct {
	Data           []byte
	MIMEType       string
	Width          int
	Height         int
	OriginalWidth  int
	OriginalHeight int
	Resized        bool
	Hints          []string
}

func detectImageMimeType(head []byte) string {
	switch {
	case len(head) >= 8 && bytes.Equal(head[:8], pngSignature):
		return "image/png"
	case len(head) >= 3 && head[0] == 0xff && head[1] == 0xd8 && head[2] == 0xff:
		return "image/jpeg"
	case len(head) >= 6 && (string(head[:6]) == "GIF87a" || string(head[:6]) == "GIF89a"):
		return "image/gif"
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		return "image/webp"
	}
	if len(head) >= 26 && head[0] == 'B' && head[1] == 'M' {
		declared := binary.LittleEndian.Uint32(head[2:6])
		offset := binary.LittleEndian.Uint32(head[10:14])
		dib := binary.LittleEndian.Uint32(head[14:18])
		if declared >= 26 && offset >= 14+dib && (declared == 0 || offset < declared) {
			return "image/bmp"
		}
	}
	return ""
}

func validateImageDimensions(width, height int) error {
	if width <= 0 || height <= 0 {
		return fmt.Errorf("invalid image dimensions %dx%d", width, height)
	}
	if width > MaxImageSide || height > MaxImageSide || int64(width)*int64(height) > MaxImagePixels {
		return fmt.Errorf("image is %dx%d, exceeds %dpx side or %d pixel limit", width, height, MaxImageSide, MaxImagePixels)
	}
	return nil
}

func processImage(data []byte, mimeType string) (*processedImage, error) {
	if len(data) > MaxImageFileBytes {
		return nil, fmt.Errorf("image is %s, exceeds %s limit", formatSize(len(data)), formatSize(MaxImageFileBytes))
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode image header: %w", err)
	}
	if err := validateImageDimensions(cfg.Width, cfg.Height); err != nil {
		return nil, err
	}

	animatedPNG := mimeType == "image/png" && isAnimatedPNG(data)
	mustReencode := mimeType == "image/bmp" || mimeType == "image/gif" || animatedPNG
	withinLimits := cfg.Width <= MaxImageDimension && cfg.Height <= MaxImageDimension &&
		base64.StdEncoding.EncodedLen(len(data)) <= MaxImageBase64
	if withinLimits && !mustReencode {
		return &processedImage{
			Data:           data,
			MIMEType:       mimeType,
			Width:          cfg.Width,
			Height:         cfg.Height,
			OriginalWidth:  cfg.Width,
			OriginalHeight: cfg.Height,
		}, nil
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode image: %w", err)
	}
	img = resizeToFit(img, MaxImageDimension)
	encoded, outMime, outImg, err := encodeImage(img, MaxImageBase64)
	if err != nil {
		return nil, err
	}

	bounds := outImg.Bounds()
	result := &processedImage{
		Data:           encoded,
		MIMEType:       outMime,
		Width:          bounds.Dx(),
		Height:         bounds.Dy(),
		OriginalWidth:  cfg.Width,
		OriginalHeight: cfg.Height,
		Resized:        bounds.Dx() != cfg.Width || bounds.Dy() != cfg.Height,
	}
	if result.Resized {
		scale := float64(cfg.Width) / float64(bounds.Dx())
		result.Hints = append(result.Hints, fmt.Sprintf(
			"[Image: original %dx%d, displayed at %dx%d. Multiply coordinates by %.2f to map to original image.]",
			cfg.Width, cfg.Height, bounds.Dx(), bounds.Dy(), scale))
	}
	return result, nil
}

func resizeToFit(img image.Image, maxDim int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxDim && h <= maxDim {
		return img
	}
	scale := math.Min(float64(maxDim)/float64(w), float64(maxDim)/float64(h))
	return scaleImage(img, scale)
}

func scaleImage(img image.Image, scale float64) image.Image {
	b := img.Bounds()
	w := int(math.Round(float64(b.Dx()) * scale))
	h := int(math.Round(float64(b.Dy()) * scale))
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}

func encodeImage(img image.Image, maxBase64 int) ([]byte, string, image.Image, error) {
	current := img
	for attempt := 0; attempt < 8; attempt++ {
		type candidate struct {
			data []byte
			mime string
		}
		var candidates []candidate

		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, current); err == nil {
			candidates = append(candidates, candidate{pngBuf.Bytes(), "image/png"})
		}
		for _, quality := range []int{80, 70, 55, 40} {
			var jpgBuf bytes.Buffer
			if err := jpeg.Encode(&jpgBuf, current, &jpeg.Options{Quality: quality}); err == nil {
				candidates = append(candidates, candidate{jpgBuf.Bytes(), "image/jpeg"})
			}
		}

		var best []byte
		bestMime := ""
		bestSize := -1
		for _, candidate := range candidates {
			size := base64.StdEncoding.EncodedLen(len(candidate.data))
			if size <= maxBase64 && (bestSize < 0 || size < bestSize) {
				best = candidate.data
				bestMime = candidate.mime
				bestSize = size
			}
		}
		if best != nil {
			return best, bestMime, current, nil
		}

		current = scaleImage(current, 0.75)
		if current.Bounds().Dx() < 64 || current.Bounds().Dy() < 64 {
			break
		}
	}
	return nil, "", nil, errors.New("image could not be resized below the inline image size limit")
}

func isAnimatedPNG(data []byte) bool {
	if len(data) < 8 || !bytes.Equal(data[:8], pngSignature) {
		return false
	}
	offset := 8
	for offset+8 <= len(data) {
		length := int(binary.BigEndian.Uint32(data[offset:]))
		typ := string(data[offset+4 : offset+8])
		if typ == "acTL" {
			return true
		}
		if typ == "IDAT" {
			return false
		}
		next := offset + 8 + length + 4
		if next <= offset || next > len(data) {
			return false
		}
		offset = next
	}
	return false
}
