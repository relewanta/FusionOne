package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"github.com/stretchr/testify/require"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestGuideImageEncodingLimitsAlphaAndScreenshots(t *testing.T) {
	ctx := context.Background()
	src := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	src.SetNRGBA(4, 5, color.NRGBA{R: 180, G: 20, B: 40, A: 72})
	var input bytes.Buffer
	require.NoError(t, png.Encode(&input, src))
	data, mime, w, h, err := encodeGuideImage(ctx, input.Bytes())
	require.NoError(t, err)
	require.Equal(t, "image/png", mime)
	require.Equal(t, 64, w)
	require.Equal(t, 64, h)
	decoded, err := png.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	_, _, _, alpha := decoded.At(4, 5).RGBA()
	require.Equal(t, uint32(72*257), alpha)
	long := image.NewGray(image.Rect(0, 0, 540, 9109))
	for y := 0; y < 9109; y++ {
		for x := 0; x < 540; x++ {
			long.SetGray(x, y, color.Gray{Y: byte((y/3 + x/6) % 200)})
		}
	}
	input.Reset()
	require.NoError(t, jpeg.Encode(&input, long, &jpeg.Options{Quality: 100}))
	original := append(input.Bytes(), []byte("SECRET-GPS-AND-EXTRA-HTML")...)
	data, mime, w, h, err = encodeGuideImage(ctx, original)
	require.NoError(t, err)
	require.Equal(t, 540, w)
	require.Equal(t, 9109, h)
	require.Equal(t, "image/jpeg", mime)
	require.Less(t, len(data), len(original))
	require.NotContains(t, string(data), "SECRET-GPS")
	t.Logf("long JPG stored %d -> %d bytes; %dx%d", len(original), len(data), w, h)
	require.Greater(t, len(data), 0)
	bomb := append([]byte(nil), input.Bytes()...)
	_, _, _, _, err = encodeGuideImage(ctx, []byte("<svg onload=alert(1)></svg>"))
	require.ErrorIs(t, err, ErrGuideImageInvalid)
	input.Reset()
	require.NoError(t, png.Encode(&input, src))
	bomb = append(bomb[:0], input.Bytes()...)
	binary.BigEndian.PutUint32(bomb[16:20], 10000)
	binary.BigEndian.PutUint32(bomb[20:24], 10000)
	binary.BigEndian.PutUint32(bomb[29:33], crc32.ChecksumIEEE(bomb[12:29]))
	_, _, _, _, err = encodeGuideImage(ctx, bomb)
	require.ErrorIs(t, err, ErrGuideImageInvalid)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, _, _, _, err = encodeGuideImage(cancelled, input.Bytes())
	require.ErrorIs(t, err, context.Canceled)
}
func TestGuideImageAllOrientations(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	src.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
	expected := map[uint16][2]int{2: {2, 0}, 3: {2, 1}, 4: {0, 1}, 5: {0, 0}, 6: {1, 0}, 7: {1, 2}, 8: {0, 2}}
	for orientation, point := range expected {
		got, err := orientGuideImage(context.Background(), src, orientation)
		require.NoError(t, err)
		red, green, blue, _ := got.At(point[0], point[1]).RGBA()
		require.Equal(t, uint32(65535), red)
		require.Zero(t, green)
		require.Zero(t, blue)
	}
}
