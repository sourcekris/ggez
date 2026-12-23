package oled

import (
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
)

// ImageOptions controls how an image is converted to a 1-bit 128x40 bitmap.
type ImageOptions struct {
	Threshold uint8 // luminance cutoff [0..255] (default 128 if 0)
	Dither    bool  // use Floyd-Steinberg error-diffusion dithering
	Invert    bool  // invert final 1-bit image
}

// LoadImageFile decodes a PNG, JPEG, or GIF file and fits it into 128x40.
func LoadImageFile(path string, opts ImageOptions) (*Bitmap, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open image: %w", err)
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("decode image %q: %w", path, err)
	}
	return FromImage(img, opts), nil
}

// FromImage scales an image (preserving aspect ratio, centered on black,
// alpha-composited over black) into a 128x40 1-bit Bitmap.
func FromImage(img image.Image, opts ImageOptions) *Bitmap {
	bounds := img.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return New()
	}

	// Preserve aspect ratio within 128x40.
	scaleX := float64(Width) / float64(srcW)
	scaleY := float64(Height) / float64(srcH)
	scale := math.Min(scaleX, scaleY)
	dstW := int(math.Round(float64(srcW) * scale))
	dstH := int(math.Round(float64(srcH) * scale))
	if dstW < 1 {
		dstW = 1
	}
	if dstH < 1 {
		dstH = 1
	}
	offX := (Width - dstW) / 2
	offY := (Height - dstH) / 2

	// Sample into grayscale float grid [0..255] via box-averaging / bilinear sampling.
	var gray [Height][Width]float64
	for dy := 0; dy < dstH; dy++ {
		sy0 := float64(dy) / scale
		sy1 := float64(dy+1) / scale
		yStart := int(math.Floor(sy0))
		yEnd := int(math.Ceil(sy1))
		if yEnd <= yStart {
			yEnd = yStart + 1
		}
		if yEnd > srcH {
			yEnd = srcH
		}

		for dx := 0; dx < dstW; dx++ {
			sx0 := float64(dx) / scale
			sx1 := float64(dx+1) / scale
			xStart := int(math.Floor(sx0))
			xEnd := int(math.Ceil(sx1))
			if xEnd <= xStart {
				xEnd = xStart + 1
			}
			if xEnd > srcW {
				xEnd = srcW
			}

			var sum float64
			var count int
			for sy := yStart; sy < yEnd; sy++ {
				for sx := xStart; sx < xEnd; sx++ {
					r, g, bl, _ := img.At(bounds.Min.X+sx, bounds.Min.Y+sy).RGBA()
					// RGBA() already returns alpha-premultiplied 16-bit values (composited over black).
					lum := (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(bl)) / 257.0
					sum += lum
					count++
				}
			}
			if count > 0 {
				gray[offY+dy][offX+dx] = sum / float64(count)
			}
		}
	}

	thresh := float64(opts.Threshold)
	if opts.Threshold == 0 {
		thresh = 128
	}

	b := New()
	if opts.Dither {
		for y := 0; y < Height; y++ {
			for x := 0; x < Width; x++ {
				oldVal := gray[y][x]
				var newVal float64
				if oldVal >= thresh {
					newVal = 255
					b.Set(x, y, true)
				}
				errVal := oldVal - newVal
				if x+1 < Width {
					gray[y][x+1] += errVal * (7.0 / 16.0)
				}
				if y+1 < Height {
					if x > 0 {
						gray[y+1][x-1] += errVal * (3.0 / 16.0)
					}
					gray[y+1][x] += errVal * (5.0 / 16.0)
					if x+1 < Width {
						gray[y+1][x+1] += errVal * (1.0 / 16.0)
					}
				}
			}
		}
	} else {
		for y := 0; y < Height; y++ {
			for x := 0; x < Width; x++ {
				if gray[y][x] >= thresh {
					b.Set(x, y, true)
				}
			}
		}
	}

	if opts.Invert {
		b.Invert()
	}
	return b
}
