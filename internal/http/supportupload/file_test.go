package supportupload

import (
	"bytes"
	"mime/multipart"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

type testFile struct{ *bytes.Reader }

func (f testFile) Close() error { return nil }

func TestReadEnforcesSniffedFileLimitsBeforeAllocating(t *testing.T) {
	for _, tc := range []struct {
		name, prefix string
		size         int64
	}{
		{"video-too-large", "\x00\x00\x00\x14ftypqt  ", (100 << 20) + 1},
		{"disguised-document", "%PDF-1.4\n", (20 << 20) + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			data, _, release, ok := Read(w, httptest.NewRequest("POST", "/", nil), testFile{bytes.NewReader([]byte(tc.prefix))}, &multipart.FileHeader{Filename: "movie.mp4", Size: tc.size})
			require.False(t, ok)
			require.Nil(t, data)
			require.Nil(t, release)
			require.Equal(t, 413, w.Code)
		})
	}
}
func TestReadReturnsExactBytesAndRejectsTruncation(t *testing.T) {
	for _, mismatch := range []int{0, -1, 1} {
		source := []byte("%PDF-1.4\nattachment")
		w := httptest.NewRecorder()
		data, kind, release, ok := Read(w, httptest.NewRequest("POST", "/", nil), testFile{bytes.NewReader(source)}, &multipart.FileHeader{Size: int64(len(source) + mismatch)})
		if mismatch != 0 {
			require.False(t, ok)
			require.Equal(t, 400, w.Code)
			continue
		}
		require.True(t, ok)
		require.Equal(t, "application/pdf", kind)
		require.Equal(t, source, data)
		release()
		release()
	}
}
