package service

import (
	"bytes"
	"context"
	"github.com/stretchr/testify/require"
	"io"
	"sync"
	"testing"
)

func TestSupportMediaExactSizeAndLazyOpen(t *testing.T) {
	for _, tt := range []struct {
		name string
		size int64
		data string
		ok   bool
	}{{"exact", 3, "abc", true}, {"short", 4, "abc", false}, {"extra", 2, "abc", false}, {"unknown", 0, "abc", false}, {"large", 20<<20 + 1, "", false}, {"negative", -1, "", false}} {
		t.Run(tt.name, func(t *testing.T) {
			opened := false
			data, e := readSupportMedia(context.Background(), &IncomingMedia{Size: tt.size, Open: func(context.Context) (io.ReadCloser, error) {
				opened = true
				return io.NopCloser(bytes.NewBufferString(tt.data)), nil
			}})
			if tt.ok {
				require.NoError(t, e)
				require.Equal(t, tt.data, string(data))
			} else {
				require.Error(t, e)
			}
			if tt.size <= 0 || tt.size > 20<<20 {
				require.False(t, opened)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, e := readSupportMedia(ctx, &IncomingMedia{Size: 1, Reader: bytes.NewBufferString("a")})
	require.ErrorIs(t, e, context.Canceled)
}
func TestSupportMediaCancellationClosesReader(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	reader, writer := io.Pipe()
	defer writer.Close()
	opened := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() { defer cancel(); <-opened; cancel() })
	_, e := readSupportMedia(ctx, &IncomingMedia{Size: 1, Open: func(context.Context) (io.ReadCloser, error) { close(opened); return reader, nil }})
	require.Error(t, e)
	wg.Wait()
}
