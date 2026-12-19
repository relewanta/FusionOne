package supportupload

import (
	"io"
	"mime/multipart"
	"net/http"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/service"
)

// Header.Size is computed by ParseMultipartForm, not trusted from the browser.
// Sniff before allocating: only actual MP4/MOV receives the 100 MiB allowance.
func Read(w http.ResponseWriter, r *http.Request, file multipart.File, header *multipart.FileHeader) ([]byte, string, func(), bool) {
	var prefix [512]byte
	n, err := io.ReadFull(file, prefix[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		httputil.RespondError(w, 400, "Не удалось прочитать файл")
		return nil, "", nil, false
	}
	kind := service.DetectSupportContentType(prefix[:n])
	if err := service.ValidateSupportFileSize(header.Size, kind); err != nil {
		httputil.RespondError(w, 413, err.Error())
		return nil, "", nil, false
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil || r.Context().Err() != nil {
		httputil.RespondError(w, 400, "Не удалось подготовить файл к отправке")
		return nil, "", nil, false
	}
	release, ok := middleware.AcquireSupportFileMemoryContext(w, r, header.Size)
	if !ok {
		return nil, "", nil, false
	}
	data := make([]byte, int(header.Size))
	_, err = io.ReadFull(file, data)
	var extra [1]byte
	extraN, extraErr := file.Read(extra[:])
	if err != nil || extraN != 0 || (extraErr != nil && extraErr != io.EOF) || r.Context().Err() != nil {
		release()
		httputil.RespondError(w, 400, "Не удалось прочитать файл целиком. Повторите отправку.")
		return nil, "", nil, false
	}
	return data, kind, release, true
}
