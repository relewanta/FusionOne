package service

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"sync"
	"testing"
)

func TestGuideImageAdmissionBoundsQueuedRequestsAndBytes(t *testing.T) {
	var admission guideImageAdmission
	for i := 0; i < GuideImageMaxConcurrentUploads; i++ {
		if !admission.acquire(guideImageMaxInFlightBytes / GuideImageMaxConcurrentUploads) {
			t.Fatalf("request %d should fit the bounded admission budget", i+1)
		}
	}
	if admission.acquire(1) {
		t.Fatal("request beyond the in-flight byte budget was admitted")
	}
	if admission.acquire(-1) {
		t.Fatal("negative request size was admitted")
	}
	admission.release(guideImageMaxInFlightBytes / GuideImageMaxConcurrentUploads)
	if !admission.acquire(1) {
		t.Fatal("released admission capacity was not reusable")
	}
	for i := 1; i < GuideImageMaxConcurrentUploads; i++ {
		admission.release(guideImageMaxInFlightBytes / GuideImageMaxConcurrentUploads)
	}
	admission.release(1)
	if admission.requests != 0 || admission.bytes != 0 {
		t.Fatalf("admission budget leaked: requests=%d bytes=%d", admission.requests, admission.bytes)
	}
}

func TestGuideImageDecoderSlotIsScopedToEncoding(t *testing.T) {
	var source bytes.Buffer
	if err := png.Encode(&source, image.NewNRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	data := source.Bytes()
	storageStarted := make(chan struct{})
	storageRelease := make(chan struct{})
	encoded, _, _, _, err := encodeGuideImageWithSlot(context.Background(), data)
	if err != nil || len(encoded) == 0 {
		t.Fatalf("first encode failed: %v", err)
	}
	go func() {
		close(storageStarted)
		<-storageRelease
	}()
	<-storageStarted
	if len(guideImageSlot) != 0 {
		t.Fatal("slow storage phase retained the decoder slot")
	}
	if _, _, _, _, err = encodeGuideImageWithSlot(context.Background(), data); err != nil {
		t.Fatalf("second upload could not decode during the first storage wait: %v", err)
	}
	close(storageRelease)
}

func TestGuideImageAdmissionConcurrentBound(t *testing.T) {
	var admission guideImageAdmission
	start := make(chan struct{})
	release := make(chan struct{})
	results := make(chan bool, 64)
	var wg sync.WaitGroup
	for i := 0; i < cap(results); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			ok := admission.acquire(1)
			results <- ok
			if ok {
				<-release
				admission.release(1)
			}
		}()
	}
	close(start)
	accepted := 0
	for i := 0; i < cap(results); i++ {
		if <-results {
			accepted++
		}
	}
	close(release)
	wg.Wait()
	if accepted != GuideImageMaxConcurrentUploads {
		t.Fatalf("admitted %d concurrent requests, want %d", accepted, GuideImageMaxConcurrentUploads)
	}
	if admission.requests != 0 || admission.bytes != 0 {
		t.Fatalf("admission budget leaked: requests=%d bytes=%d", admission.requests, admission.bytes)
	}
}
