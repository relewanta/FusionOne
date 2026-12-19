package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/draw"
	"image/jpeg"
	"math"
)

// One bounded decode/resize at a time. Older clients can still upload originals;
// storage must not depend solely on successful JavaScript image preparation.
var supportPhotoSlot = make(chan struct{}, 1)

func optimizeSupportJPEG(ctx context.Context, data []byte) []byte {
	if len(data) < 256<<10 || data[0] != 0xff || data[1] != 0xd8 {
		return data
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return data
	}
	longScreenshot := float64(max(cfg.Width, cfg.Height))/float64(min(cfg.Width, cfg.Height)) > 2.4
	maxPixels, maxSide := int64(16_000_000), 8192
	if longScreenshot {
		// JPEG supports tall images without allocating a full RGBA canvas. Keep
		// their dimensions, bound the decoded pixels, and reuse the single worker.
		maxPixels, maxSide = 50_000_000, 65535
	} else if len(data) < 1<<20 {
		return data
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxPixels || max(cfg.Width, cfg.Height) > maxSide {
		return data
	}
	select {
	case supportPhotoSlot <- struct{}{}:
		defer func() { <-supportPhotoSlot }()
	case <-ctx.Done():
		return data
	}
	if ctx.Err() != nil {
		return data
	}
	src, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return data
	}
	w, h := cfg.Width, cfg.Height
	if !longScreenshot && max(w, h) > 2560 {
		scale := 2560 / float64(max(w, h))
		w, h = max(1, int(math.Round(float64(w)*scale))), max(1, int(math.Round(float64(h)*scale)))
		var ok bool
		src, ok = resizeSupportPhoto(ctx, src, w, h)
		if !ok {
			return data
		}
	}
	quality := 82
	if longScreenshot {
		quality = 86
	}
	var out bytes.Buffer
	if ctx.Err() != nil || jpeg.Encode(&out, src, &jpeg.Options{Quality: quality}) != nil {
		return data
	}
	if out.Len() > 1<<20 {
		out.Reset()
		quality = 76
		if longScreenshot {
			quality = 80
		}
		if ctx.Err() != nil || jpeg.Encode(&out, src, &jpeg.Options{Quality: quality}) != nil {
			return data
		}
	}
	if out.Len()*10 >= len(data)*9 || ctx.Err() != nil {
		return data
	}
	optimized := out.Bytes()
	if rotation := supportJPEGOrientation(data); rotation != 1 {
		// Keep only the small orientation tag. Resizing does not change raw pixel
		// orientation; stripping this tag would rotate portrait camera photos.
		tag := []byte{0xff, 0xe1, 0, 34, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, byte(rotation), 0, 0, 0, 0, 0, 0, 0}
		result := make([]byte, 0, len(optimized)+len(tag))
		result = append(result, optimized[:2]...)
		result = append(result, tag...)
		optimized = append(result, optimized[2:]...)
	}
	return optimized
}

func resizeSupportPhoto(ctx context.Context, src image.Image, width, height int) (image.Image, bool) {
	bounds := src.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(rgba, rgba.Bounds(), src, bounds.Min, draw.Src)
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	sx, sy := float64(bounds.Dx())/float64(width), float64(bounds.Dy())/float64(height)
	for y := range height {
		if y%16 == 0 && ctx.Err() != nil {
			return nil, false
		}
		fy := max(0, (float64(y)+0.5)*sy-0.5)
		y0 := int(fy)
		y1 := min(y0+1, bounds.Dy()-1)
		wy := fy - float64(y0)
		for x := range width {
			fx := max(0, (float64(x)+0.5)*sx-0.5)
			x0 := int(fx)
			x1 := min(x0+1, bounds.Dx()-1)
			wx := fx - float64(x0)
			i00, i10 := y0*rgba.Stride+x0*4, y0*rgba.Stride+x1*4
			i01, i11 := y1*rgba.Stride+x0*4, y1*rgba.Stride+x1*4
			at := y*dst.Stride + x*4
			for channel := range 3 {
				top := float64(rgba.Pix[i00+channel])*(1-wx) + float64(rgba.Pix[i10+channel])*wx
				bottom := float64(rgba.Pix[i01+channel])*(1-wx) + float64(rgba.Pix[i11+channel])*wx
				dst.Pix[at+channel] = byte(math.Round(top*(1-wy) + bottom*wy))
			}
			dst.Pix[at+3] = 255
		}
	}
	return dst, true
}

func supportJPEGOrientation(data []byte) uint16 {
	for at := 2; at+4 <= len(data); {
		if data[at] != 0xff {
			break
		}
		for at < len(data) && data[at] == 0xff {
			at++
		}
		if at+3 > len(data) {
			break
		}
		marker := data[at]
		at++
		if marker == 0xda || marker == 0xd9 {
			break
		}
		if marker == 1 || marker >= 0xd0 && marker <= 0xd7 {
			continue
		}
		size := int(binary.BigEndian.Uint16(data[at:]))
		if size < 2 || size > len(data)-at {
			break
		}
		if marker == 0xe1 && size >= 16 && bytes.Equal(data[at+2:at+8], []byte("Exif\x00\x00")) {
			tiff := data[at+8 : at+size]
			var order binary.ByteOrder
			switch string(tiff[:2]) {
			case "II":
				order = binary.LittleEndian
			case "MM":
				order = binary.BigEndian
			default:
				return 1
			}
			if order.Uint16(tiff[2:]) != 42 {
				return 1
			}
			directory := uint64(order.Uint32(tiff[4:]))
			if directory+2 > uint64(len(tiff)) {
				return 1
			}
			count := order.Uint16(tiff[directory:])
			for n := uint64(0); n < uint64(count); n++ {
				entry := directory + 2 + n*12
				if entry+12 > uint64(len(tiff)) {
					break
				}
				v := tiff[entry : entry+12]
				if order.Uint16(v) == 0x112 && order.Uint16(v[2:]) == 3 && order.Uint32(v[4:]) == 1 {
					rotation := order.Uint16(v[8:])
					if rotation >= 1 && rotation <= 8 {
						return rotation
					}
				}
			}
		}
		at += size
	}
	return 1
}
