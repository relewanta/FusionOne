package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const supportVideoBudget = 8 * time.Second

// Shared across all support users and operators in this backend process.
// Never queue encoders behind an HTTP request: a busy encoder keeps the original.
var supportVideoSlot = make(chan struct{}, 1)

type supportVideoProbe struct {
	Streams []struct {
		CodecType     string `json:"codec_type"`
		CodecName     string `json:"codec_name"`
		Width         int    `json:"width"`
		Height        int    `json:"height"`
		FrameRate     string `json:"avg_frame_rate"`
		ColorTransfer string `json:"color_transfer"`
		Duration      string `json:"duration"`
		SideData      []struct {
			Rotation float64 `json:"rotation"`
		} `json:"side_data_list"`
	} `json:"streams"`
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
}

type supportVideoInfo struct {
	width, height, audio    int
	duration, fps, rotation float64
}

func (p supportVideoProbe) info() (supportVideoInfo, bool) {
	var info supportVideoInfo
	videos := 0
	if len(p.Streams) > 8 {
		return info, false
	}
	info.duration, _ = strconv.ParseFloat(p.Format.Duration, 64)
	for _, stream := range p.Streams {
		switch stream.CodecType {
		case "video":
			videos++
			info.width, info.height = stream.Width, stream.Height
			if stream.ColorTransfer == "smpte2084" || stream.ColorTransfer == "arib-std-b67" {
				return info, false
			} // Preserve HDR instead of washing out SDR colours.
			parts := strings.Split(stream.FrameRate, "/")
			if len(parts) != 2 {
				return info, false
			}
			n, _ := strconv.ParseFloat(parts[0], 64)
			d, _ := strconv.ParseFloat(parts[1], 64)
			info.fps = n / d
			for _, side := range stream.SideData {
				info.rotation = side.Rotation
			}
		case "audio":
			info.audio++
		}
	}
	ok := videos == 1 && info.audio <= 1 && info.width >= 2 && info.height >= 2 &&
		info.width <= 4096 && info.height <= 4096 && int64(info.width)*int64(info.height) <= 4096*2160 &&
		info.duration > 0 && info.duration <= 180 && !math.IsNaN(info.duration) && !math.IsInf(info.duration, 0) &&
		info.fps > 0 && info.fps <= 120 && !math.IsNaN(info.fps) && !math.IsInf(info.fps, 0)
	return info, ok
}

// All commands receive fixed local file paths as argv, never a shell command
// containing user input. The constant shell wrapper applies child-only limits,
// then exec replaces it so CommandContext kills the actual codec on cancellation.
func runSupportCodec(ctx context.Context, binary string, output io.Writer, args ...string) error {
	argv := append([]string{"-c", `ulimit -v 786432 && ulimit -s 2048 && ulimit -t 8 && ulimit -n 64 && exec "$@"`, "support-codec", binary}, args...)
	cmd := exec.CommandContext(ctx, "/bin/sh", argv...)
	// glibc otherwise reserves large arenas per mux/audio thread, exhausting the
	// address-space budget without corresponding resident memory. Harmless on musl.
	// Codecs do not need application tokens, database URLs or proxy credentials.
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C", "MALLOC_ARENA_MAX=2"}
	cmd.Stdout, cmd.Stderr = output, io.Discard
	cmd.WaitDelay = 200 * time.Millisecond
	return cmd.Run()
}

type supportProbeOutput struct{ bytes.Buffer }

func (b *supportProbeOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 64<<10 {
		return 0, fmt.Errorf("video metadata exceeds budget")
	}
	return b.Buffer.Write(p)
}

func probeSupportVideo(ctx context.Context, binary, name string) (supportVideoProbe, error) {
	var out supportProbeOutput
	err := runSupportCodec(ctx, binary, &out, "-v", "error", "-max_alloc", "67108864", "-threads", "1",
		"-protocol_whitelist", "file", "-f", "mov", "-enable_drefs", "0", "-use_absolute_path", "0",
		"-probesize", "1048576", "-analyzeduration", "2000000",
		"-show_entries", "format=duration:stream=codec_type,codec_name,width,height,avg_frame_rate,color_transfer,duration:stream_side_data=rotation",
		"-of", "json", name)
	var probe supportVideoProbe
	if err == nil {
		err = json.Unmarshal(out.Bytes(), &probe)
	}
	return probe, err
}

func optimizeSupportVideo(ctx context.Context, data []byte) ([]byte, bool) {
	kind := DetectSupportContentType(data)
	if len(data) < 512<<10 || len(data) > SupportVideoLimit || (kind != "video/mp4" && kind != "video/quicktime") || ctx.Err() != nil {
		return data, false
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return data, false
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return data, false
	}
	select {
	case supportVideoSlot <- struct{}{}:
		defer func() { <-supportVideoSlot }()
	default:
		return data, false
	}
	budget := supportVideoBudget
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(deadline)-2*time.Second)
	}
	if budget < time.Second {
		return data, false
	}
	job, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	dir, err := os.MkdirTemp("", "fusion-support-video-*")
	if err != nil {
		return data, false
	}
	defer os.RemoveAll(dir)
	input, output := filepath.Join(dir, "input.mov"), filepath.Join(dir, "output.mp4")
	if os.WriteFile(input, data, 0600) != nil {
		return data, false
	}
	probe, err := probeSupportVideo(job, ffprobe, input)
	if err != nil {
		return data, false
	}
	info, ok := probe.info()
	if !ok {
		return data, false
	}
	fps := strconv.FormatFloat(min(30, info.fps), 'f', 6, 64)
	filter := "scale=w='min(1280,iw)':h='min(1280,ih)':force_original_aspect_ratio=decrease:force_divisible_by=2:flags=bilinear,fps=" + fps
	err = runSupportCodec(job, ffmpeg, io.Discard,
		"-hide_banner", "-v", "error", "-nostdin", "-y", "-max_alloc", "67108864",
		"-threads", "1", "-filter_threads", "1", "-filter_complex_threads", "1", "-max_pixels", "8847360",
		"-protocol_whitelist", "file", "-f", "mov", "-enable_drefs", "0", "-use_absolute_path", "0",
		"-probesize", "1048576", "-analyzeduration", "2000000", "-i", input,
		"-map", "0:v:0", "-map", "0:a:0?", "-sn", "-dn", "-map_metadata", "-1", "-map_chapters", "-1",
		"-vf", filter, "-c:v", "libx264", "-preset", "veryfast", "-crf", "26", "-pix_fmt", "yuv420p", "-threads", "1",
		"-maxrate", "3000k", "-bufsize", "6000k", "-c:a", "aac", "-b:a", "96k", "-ac", "2",
		"-metadata:s:v:0", "rotate=0", "-movflags", "+faststart", "-fs", "20971520", output)
	if err != nil || job.Err() != nil {
		return data, false
	}
	stat, err := os.Stat(output)
	if err != nil || stat.Size() <= 0 || stat.Size()*10 >= int64(len(data))*9 {
		return data, false
	}
	result, err := probeSupportVideo(job, ffprobe, output)
	if err != nil {
		return data, false
	}
	stored, ok := result.info()
	if !ok || stored.audio != info.audio || max(stored.width, stored.height) > 1280 || stored.fps > 30.01 ||
		math.Abs(stored.duration-info.duration) > .15 || math.Abs(stored.rotation) > .01 {
		return data, false
	}
	if len(result.Streams) == 0 || result.Streams[0].CodecName != "h264" {
		return data, false
	}
	optimized, err := os.ReadFile(output)
	if err != nil || job.Err() != nil || DetectSupportContentType(optimized) != "video/mp4" {
		return data, false
	}
	return optimized, true
}

func prepareSupportMedia(ctx context.Context, data []byte, fileName string) ([]byte, string, string) {
	data = optimizeSupportJPEG(ctx, data)
	if video, changed := optimizeSupportVideo(ctx, data); changed {
		data = video
		fileName = filepath.Base(fileName)
		fileName = strings.TrimSuffix(fileName, filepath.Ext(fileName))
		if fileName == "" || fileName == "." || fileName == ".." {
			fileName = "video"
		}
		fileName += ".mp4"
	}
	return data, DetectSupportContentType(data), fileName
}
