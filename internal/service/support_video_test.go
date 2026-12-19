package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func supportVideoFixture(t *testing.T, mov, rotated, audio bool) []byte {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is required for real video codec tests")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is required for video codec tests")
	}
	dir := t.TempDir()
	name := filepath.Join(dir, "original.mp4")
	args := []string{"-hide_banner", "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=24:duration=2"}
	if audio {
		args = append(args, "-f", "lavfi", "-i", "sine=frequency=880:sample_rate=48000:duration=2")
	}
	args = append(args, "-c:v", "libx264", "-preset", "ultrafast", "-crf", "8", "-pix_fmt", "yuv420p", "-threads", "1")
	if audio {
		args = append(args, "-c:a", "aac", "-b:a", "192k")
	}
	args = append(args, name)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result, err := exec.CommandContext(ctx, ffmpeg, args...).CombinedOutput()
	require.NoError(t, err, string(result))
	if mov || rotated {
		other := filepath.Join(dir, "camera.mov")
		args = []string{"-hide_banner", "-v", "error", "-y"}
		if rotated {
			args = append(args, "-display_rotation", "90")
		}
		args = append(args, "-i", name, "-c", "copy")
		args = append(args, other)
		result, err = exec.CommandContext(ctx, ffmpeg, args...).CombinedOutput()
		require.NoError(t, err, string(result))
		name = other
	}
	data, err := os.ReadFile(name)
	require.NoError(t, err)
	require.Greater(t, len(data), 512<<10)
	return data
}

func TestSupportVideoCompressesRealMP4AndMOV(t *testing.T) {
	for _, tc := range []struct {
		name                string
		mov, rotated, audio bool
	}{
		{"mp4-with-sound", false, false, true},
		{"portrait-mov-with-sound", true, true, true},
		{"silent-mov", true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := supportVideoFixture(t, tc.mov, tc.rotated, tc.audio)
			started := time.Now()
			optimized, kind, name := prepareSupportMedia(context.Background(), original, "camera;test.mov")
			require.Less(t, len(optimized), len(original)*9/10, "the actual encoded file must be smaller")
			require.Less(t, time.Since(started), 9*time.Second)
			require.Equal(t, "video/mp4", kind)
			require.Equal(t, "camera;test.mp4", name)
			dir := t.TempDir()
			file := filepath.Join(dir, "optimized.mp4")
			require.NoError(t, os.WriteFile(file, optimized, 0600))
			probe, err := probeSupportVideo(context.Background(), "ffprobe", file)
			require.NoError(t, err)
			info, valid := probe.info()
			require.True(t, valid)
			require.InDelta(t, 2, info.duration, .1)
			require.InDelta(t, 0, info.rotation, .01)
			if tc.rotated {
				require.Equal(t, 720, info.width)
				require.Equal(t, 1280, info.height)
			} else {
				require.Equal(t, 1280, info.width)
				require.Equal(t, 720, info.height)
			}
			if tc.audio {
				require.Equal(t, 1, info.audio)
				pcm, err := exec.Command("ffmpeg", "-v", "error", "-i", file, "-map", "0:a:0", "-t", "0.1", "-f", "s16le", "pipe:1").Output()
				require.NoError(t, err)
				require.Greater(t, len(pcm), 1000)
				require.NotEqual(t, make([]byte, len(pcm)), pcm, "the saved video retains audible samples")
			} else {
				require.Zero(t, info.audio)
			}
			// Playback can start without fetching the entire file: metadata precedes media.
			require.Less(t, bytes.Index(optimized, []byte("moov")), bytes.Index(optimized, []byte("mdat")))
			t.Logf("%s: %d -> %d bytes (%dx%d, %.2fs, audio tracks %d)", tc.name, len(original), len(optimized), info.width, info.height, info.duration, info.audio)
		})
	}
}

func TestSupportVideoFallbackDoesNotBlockUploads(t *testing.T) {
	data := make([]byte, 600<<10)
	binary.BigEndian.PutUint32(data, 24)
	copy(data[4:], "ftypisom")
	copy(data[16:], "isommp42")
	require.Equal(t, "video/mp4", DetectSupportContentType(data), "fallback fixtures must actually enter video processing")
	for _, tc := range []struct {
		name  string
		setup func() context.Context
	}{
		{"cancelled", func() context.Context { ctx, cancel := context.WithCancel(context.Background()); cancel(); return ctx }},
		{"short-deadline", func() context.Context {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			t.Cleanup(cancel)
			return ctx
		}},
		{"encoder-busy", func() context.Context {
			supportVideoSlot <- struct{}{}
			t.Cleanup(func() { <-supportVideoSlot })
			return context.Background()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := tc.setup()
			start := time.Now()
			result, changed := optimizeSupportVideo(ctx, data)
			require.False(t, changed)
			require.Equal(t, data, result)
			require.Less(t, time.Since(start), 200*time.Millisecond)
		})
	}
	t.Run("missing-codec", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		result, changed := optimizeSupportVideo(context.Background(), data)
		require.False(t, changed)
		require.Equal(t, data, result)
	})
	t.Run("malformed-mov", func(t *testing.T) {
		result, changed := optimizeSupportVideo(context.Background(), data)
		require.False(t, changed)
		require.Equal(t, data, result)
	})
	t.Run("small-and-documents", func(t *testing.T) {
		for _, source := range [][]byte{[]byte("%PDF-1.4\n"), data[:100]} {
			result, changed := optimizeSupportVideo(context.Background(), source)
			require.False(t, changed)
			require.Equal(t, source, result)
		}
	})
}

func TestSupportCodecCancellationAndLiteralArguments(t *testing.T) {
	t.Setenv("SUPPORT_CODEC_TEST_SECRET", "test-only-credential")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	require.Error(t, runSupportCodec(ctx, "/bin/sleep", io.Discard, "5"))
	require.Less(t, time.Since(start), time.Second)
	var out bytes.Buffer
	require.NoError(t, runSupportCodec(context.Background(), "/usr/bin/printf", &out, "%s", `literal;$(id) with spaces`))
	require.Equal(t, `literal;$(id) with spaces`, out.String())
	require.NoError(t, runSupportCodec(context.Background(), "/bin/sh", io.Discard, "-c", `test -z "${SUPPORT_CODEC_TEST_SECRET+x}"`), "codec processes must not inherit application credentials")
}

func TestSupportVideoRejectsUnsafeSourceBudgets(t *testing.T) {
	for _, tc := range []struct{ name, patch string }{
		{"huge-frame", `"width":1000000`}, {"long", `"duration":"181"`},
		{"hdr", `"color_transfer":"smpte2084"`}, {"zero-fps", `"avg_frame_rate":"0/0"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var probe supportVideoProbe
			raw := fmt.Sprintf(`{"format":{"duration":"2"},"streams":[{"codec_type":"video","width":1920,"height":1080,"avg_frame_rate":"24/1",%s}]}`, tc.patch)
			if tc.name == "long" {
				raw = `{"format":{"duration":"181"},"streams":[{"codec_type":"video","width":1920,"height":1080,"avg_frame_rate":"24/1"}]}`
			}
			require.NoError(t, json.Unmarshal([]byte(raw), &probe))
			_, valid := probe.info()
			require.False(t, valid)
		})
	}
}
