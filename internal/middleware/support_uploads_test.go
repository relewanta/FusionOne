package middleware

import (
	"net/http/httptest"
	"remnawave-fusion/internal/supportbudget"
	"testing"
)

func TestSupportUploadsBoundConcurrencyAndRelease(t *testing.T) {
	releases := make([]func(), 0, 4)
	defer func() {
		for _, release := range releases {
			release()
		}
	}()
	for range 4 {
		release, ok := AcquireSupportUpload(httptest.NewRecorder())
		if !ok {
			t.Fatal("capacity exhausted early")
		}
		releases = append(releases, release)
	}
	w := httptest.NewRecorder()
	if _, ok := AcquireSupportUpload(w); ok || w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatal("overload must reject before reading another attachment, with retry guidance")
	}
	releases[0]()
	releases[0]() // cleanup must not accidentally release another request's slot
	release, ok := AcquireSupportUpload(httptest.NewRecorder())
	if !ok {
		t.Fatal("released capacity was not reusable")
	}
	release()
}

func TestSupportUploadsBoundMemoryForHundredMiBVideos(t *testing.T) {
	large, ok := AcquireSupportFileMemory(httptest.NewRecorder(), 100<<20)
	if !ok {
		t.Fatal("one 100 MiB upload must fit")
	}
	defer large()
	w := httptest.NewRecorder()
	if _, ok := AcquireSupportFileMemory(w, 100<<20); ok || w.Code != 429 {
		t.Fatal("two large in-memory uploads must not fit")
	}
	small, ok := AcquireSupportFileMemory(httptest.NewRecorder(), 20<<20)
	if !ok {
		t.Fatal("a small upload should still fit alongside the video")
	}
	defer small()
	large()
	large()
	if supportbudget.Default.UsedMemory() != 21<<20 {
		t.Fatal("release must be idempotent")
	}
	small()
	if supportbudget.Default.UsedMemory() != 0 {
		t.Fatal("memory reservation leaked")
	}
}
