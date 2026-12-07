package botstage

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	_ "image/png"
)

const (
	defaultMaxFrameBytes = 512 << 10 // 512 KiB target ceiling per uploaded frame.
	minJPEGQuality       = 35
)

// EncodedFrame is a bounded JPEG frame ready for upload over the control plane.
type EncodedFrame struct {
	Data   []byte
	Width  int
	Height int
}

// CompressFrame normalizes an incoming JPEG or PNG frame to JPEG, downscaling when wider than
// maxWidth and reducing JPEG quality step-by-step until it fits within maxBytes.
// Already-small JPEGs within maxWidth are passed through untouched to avoid redundant CPU work.
func CompressFrame(raw []byte, isJPEG bool, maxWidth, quality, maxBytes int) (EncodedFrame, error) {
	if len(raw) == 0 {
		return EncodedFrame{}, errors.New("empty frame")
	}
	if maxWidth <= 0 {
		maxWidth = 800
	}
	if quality <= 0 {
		quality = 72
	}
	if quality > 95 {
		quality = 95
	}
	if maxBytes <= 0 {
		maxBytes = defaultMaxFrameBytes
	}

	if isJPEG {
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
		if err == nil && cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= maxWidth && len(raw) <= maxBytes {
			return EncodedFrame{Data: raw, Width: cfg.Width, Height: cfg.Height}, nil
		}
	}

	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return EncodedFrame{}, err
	}
	bounds := img.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return EncodedFrame{}, errors.New("invalid image dimensions")
	}
	target := img
	if srcW > maxWidth {
		dstH := max(1, (srcH*maxWidth)/srcW)
		target = downscaleBilinear(img, maxWidth, dstH)
	}

	outBounds := target.Bounds()
	outW, outH := outBounds.Dx(), outBounds.Dy()
	var buf bytes.Buffer
	q := quality
	for {
		buf.Reset()
		if err := jpeg.Encode(&buf, target, &jpeg.Options{Quality: q}); err != nil {
			return EncodedFrame{}, err
		}
		if buf.Len() <= maxBytes || q <= minJPEGQuality {
			if buf.Len() > maxBytes && outW > 320 {
				nextW := max(320, (outW*3)/4)
				nextH := max(1, (outH*nextW)/outW)
				target = downscaleBilinear(target, nextW, nextH)
				outW, outH = nextW, nextH
				continue
			}
			break
		}
		q -= 10
		if q < minJPEGQuality {
			q = minJPEGQuality
		}
	}
	out := make([]byte, buf.Len())
	copy(out, buf.Bytes())
	return EncodedFrame{Data: out, Width: outW, Height: outH}, nil
}

func downscaleBilinear(src image.Image, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	xRatio := float64(srcW) / float64(dstW)
	yRatio := float64(srcH) / float64(dstH)

	for dy := 0; dy < dstH; dy++ {
		sy := (float64(dy)+0.5)*yRatio - 0.5
		if sy < 0 {
			sy = 0
		}
		y0 := int(sy)
		y1 := min(y0+1, srcH-1)
		fy := sy - float64(y0)
		wy0 := 1.0 - fy

		for dx := 0; dx < dstW; dx++ {
			sx := (float64(dx)+0.5)*xRatio - 0.5
			if sx < 0 {
				sx = 0
			}
			x0 := int(sx)
			x1 := min(x0+1, srcW-1)
			fx := sx - float64(x0)
			wx0 := 1.0 - fx

			r00, g00, b00, _ := src.At(sb.Min.X+x0, sb.Min.Y+y0).RGBA()
			r10, g10, b10, _ := src.At(sb.Min.X+x1, sb.Min.Y+y0).RGBA()
			r01, g01, b01, _ := src.At(sb.Min.X+x0, sb.Min.Y+y1).RGBA()
			r11, g11, b11, _ := src.At(sb.Min.X+x1, sb.Min.Y+y1).RGBA()

			w00 := wx0 * wy0
			w10 := fx * wy0
			w01 := wx0 * fy
			w11 := fx * fy

			r := uint8((w00*float64(r00) + w10*float64(r10) + w01*float64(r01) + w11*float64(r11)) / 257.0)
			g := uint8((w00*float64(g00) + w10*float64(g10) + w01*float64(g01) + w11*float64(g11)) / 257.0)
			b := uint8((w00*float64(b00) + w10*float64(b10) + w01*float64(b01) + w11*float64(b11)) / 257.0)
			off := dst.PixOffset(dx, dy)
			dst.Pix[off] = r
			dst.Pix[off+1] = g
			dst.Pix[off+2] = b
			dst.Pix[off+3] = 255
		}
	}
	return dst
}
