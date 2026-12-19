package middleware

import (
	"context"
	"net/http"
	"strings"
	"time"
)

const SupportUploadTimeout = 3 * time.Minute
const GuideImageUploadTimeout = time.Minute

// Downloads must stream directly: http.TimeoutHandler buffers the whole body.
// Only authenticated support upload routes receive a longer body deadline.
func RequestTimeouts(normal time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		ordinary := Timeout(normal)(next)
		upload := Timeout(SupportUploadTimeout)(next)
		guideUpload := Timeout(GuideImageUploadTimeout)(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			controller := http.NewResponseController(w)
			if r.Method == http.MethodPost && r.URL.Path == "/api/admin/guide-images" && strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
				_ = controller.SetReadDeadline(time.Now().Add(GuideImageUploadTimeout))
				_ = controller.SetWriteDeadline(time.Now().Add(GuideImageUploadTimeout + 15*time.Second))
				guideUpload.ServeHTTP(w, r)
				return
			}
			if r.Method == http.MethodPost && (r.URL.Path == "/api/user/support/messages" || r.URL.Path == "/api/admin/support/reply") && strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
				_ = controller.SetReadDeadline(time.Now().Add(SupportUploadTimeout))
				_ = controller.SetWriteDeadline(time.Now().Add(SupportUploadTimeout + 15*time.Second))
				upload.ServeHTTP(w, r)
				return
			}
			if (r.Method == http.MethodGet || r.Method == http.MethodHead) && (strings.HasPrefix(r.URL.Path, "/api/files/") || strings.HasPrefix(r.URL.Path, "/api/web/guide-images/") || strings.HasPrefix(r.URL.Path, "/api/admin/guide-images/")) {
				_ = controller.SetWriteDeadline(time.Now().Add(10 * time.Minute))
				ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
				defer cancel()
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
			ordinary.ServeHTTP(w, r)
		})
	}
}
