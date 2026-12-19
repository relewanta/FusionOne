package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
)

func noisySupportJPEG(t *testing.T) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 2800, 2100))
	seed := uint32(17)
	for at := 0; at < len(im.Pix); at += 4 {
		for c := range 3 {
			seed = seed*1664525 + 1013904223
			im.Pix[at+c] = byte(64 + (seed >> 25))
		}
		im.Pix[at+3] = 255
	}
	var out bytes.Buffer
	require.NoError(t, jpeg.Encode(&out, im, &jpeg.Options{Quality: 98}))
	return out.Bytes()
}

func TestSupportJPEGTallScreenshotKeepsDimensionsAndAllVerticalContent(t *testing.T) {
	for _, dimensions := range [][2]int{{540, 9109}, {1024, 17000}} {
		w, h := dimensions[0], dimensions[1]
		t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
			im := image.NewGray(image.Rect(0, 0, w, h))
			seed := uint32(19)
			for i := range im.Pix {
				seed = seed*1664525 + 1013904223
				im.Pix[i] = byte(16 + (seed >> 27))
			}
			for _, mark := range []struct {
				y     int
				shade uint8
			}{{10, 100}, {h / 2, 160}, {h - 20, 220}} {
				for y := mark.y; y < mark.y+10; y++ {
					for x := range w {
						im.SetGray(x, y, color.Gray{Y: mark.shade})
					}
				}
			}
			var encoded bytes.Buffer
			require.NoError(t, jpeg.Encode(&encoded, im, &jpeg.Options{Quality: 99}))
			require.Greater(t, encoded.Len(), 1<<20)
			original := encoded.Bytes()
			out := optimizeSupportJPEG(context.Background(), original)
			require.Less(t, len(out), len(original)*8/10)
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
			require.NoError(t, err)
			require.Equal(t, w, cfg.Width)
			require.Equal(t, h, cfg.Height)
			decoded, err := jpeg.Decode(bytes.NewReader(out))
			require.NoError(t, err)
			for _, mark := range []struct {
				y     int
				shade uint8
			}{{15, 100}, {h/2 + 5, 160}, {h - 15, 220}} {
				got := color.GrayModel.Convert(decoded.At(w/2, mark.y)).(color.Gray).Y
				require.InDelta(t, mark.shade, got, 4)
			}
			require.Equal(t, w+h > 10000, supportPhotoNeedsDocument(out))
			t.Logf("tall JPEG %dx%d: %d -> %d bytes", w, h, len(original), len(out))
			// A changed header must be rejected before allocating its advertised pixels.
			for _, unsafeSize := range [][2]uint16{{1000, 60000}, {6000, 6000}} {
				unsafe := bytes.Clone(original)
				at := bytes.Index(unsafe, []byte{0xff, 0xc0})
				require.GreaterOrEqual(t, at, 0)
				binary.BigEndian.PutUint16(unsafe[at+5:], unsafeSize[1])
				binary.BigEndian.PutUint16(unsafe[at+7:], unsafeSize[0])
				require.Equal(t, unsafe, optimizeSupportJPEG(context.Background(), unsafe))
			}
		})
	}
}

func TestSupportJPEGServerFallbackShrinksRealPhotoAndPreservesOrientation(t *testing.T) {
	input := noisySupportJPEG(t)
	tag := []byte{0xff, 0xe1, 0, 34, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, 6, 0, 0, 0, 0, 0, 0, 0}
	oriented := append([]byte{}, input[:2]...)
	oriented = append(oriented, tag...)
	oriented = append(oriented, input[2:]...)
	require.EqualValues(t, 6, supportJPEGOrientation(oriented))
	optimized := optimizeSupportJPEG(context.Background(), oriented)
	require.Less(t, len(optimized), len(oriented)/2)
	require.EqualValues(t, 6, supportJPEGOrientation(optimized))
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(optimized))
	require.NoError(t, err)
	require.Equal(t, 2560, cfg.Width)
	require.Equal(t, 1920, cfg.Height)
	t.Logf("server JPEG fallback: %d -> %d bytes", len(oriented), len(optimized))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.Equal(t, oriented, optimizeSupportJPEG(ctx, oriented), "cancelled work cannot start a decode")
}

func TestSupportJPEGFallbackLeavesDocumentsAndMalformedImagesUntouched(t *testing.T) {
	for _, data := range [][]byte{nil, []byte("%PDF-1.4 test"), append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 2<<20)...), append([]byte("\xff\xd8"), make([]byte, 2<<20)...)} {
		require.Equal(t, data, optimizeSupportJPEG(context.Background(), data))
		require.EqualValues(t, 1, supportJPEGOrientation(data))
	}
}

func TestSupportWebPForwardingUsesTelegramDocument(t *testing.T) {
	data := append([]byte("RIFF\x20\x00\x00\x00WEBPVP8 "), make([]byte, 32)...)
	require.Equal(t, "image/webp", DetectSupportContentType(data))
	called := false
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		require.Equal(t, "/botTEST/sendDocument", r.URL.Path)
		require.NoError(t, r.ParseMultipartForm(1<<20))
		defer r.MultipartForm.RemoveAll()
		file, header, err := r.FormFile("document")
		require.NoError(t, err)
		defer file.Close()
		got, err := io.ReadAll(file)
		require.NoError(t, err)
		require.Equal(t, data, got)
		require.Equal(t, "screen.webp", header.Filename)
		require.Equal(t, "7", r.FormValue("message_thread_id"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":1,"chat":{"id":1,"type":"private"}}}`)
	}))
	defer api.Close()
	bot, err := tele.NewBot(tele.Settings{Token: "TEST", Offline: true, URL: api.URL, Client: api.Client()})
	require.NoError(t, err)
	svc := &SupportService{supportBot: bot}
	svc.sendMediaOrTextToTopic(&tele.Chat{ID: 1}, 7, "Screenshot", "photo", "screen.webp", data)
	require.True(t, called)
}
