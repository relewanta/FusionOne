package middleware

import (
	"context"
	"net/http"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/supportbudget"
)

func supportResourceError(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "5")
	httputil.RespondError(w, 429, "Вложения обрабатываются. Повторите позже; черновик сохранён.")
}
func AcquireSupportFileMemory(w http.ResponseWriter, size int64) (func(), bool) {
	_, release, err := supportbudget.Default.Memory(context.Background(), size)
	if err != nil {
		supportResourceError(w)
		return nil, false
	}
	return release, true
}
func AcquireSupportUpload(w http.ResponseWriter) (func(), bool) {
	_, release, err := supportbudget.Default.Slot(context.Background())
	if err != nil {
		supportResourceError(w)
		return nil, false
	}
	return release, true
}

// Carry server-side ownership through the handler into the service: no double
// allocation when the service receives bytes already bounded by HTTP ingestion.
func AcquireSupportUploadContext(w http.ResponseWriter, r *http.Request) (func(), bool) {
	ctx, release, err := supportbudget.Default.Slot(r.Context())
	if err != nil {
		supportResourceError(w)
		return nil, false
	}
	*r = *r.WithContext(ctx)
	return release, true
}
func AcquireSupportFileMemoryContext(w http.ResponseWriter, r *http.Request, size int64) (func(), bool) {
	ctx, release, err := supportbudget.Default.Memory(r.Context(), size)
	if err != nil {
		supportResourceError(w)
		return nil, false
	}
	*r = *r.WithContext(ctx)
	return release, true
}
