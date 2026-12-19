package httputil

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

type ErrorResponse struct {
	Error string `json:"error"`
}

func RespondJSON(w http.ResponseWriter, statusCode int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(statusCode)
	if data != nil {
		_ = json.NewEncoder(w).Encode(data)
	}
}

func RespondError(w http.ResponseWriter, statusCode int, message string) {
	RespondJSON(w, statusCode, ErrorResponse{Error: message})
}

func DecodeJSON(r *http.Request, w http.ResponseWriter, dst any, maxBytes int64) error {
	if maxBytes > 0 && r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	}

	dec := json.NewDecoder(r.Body)

	if err := dec.Decode(dst); err != nil {
		var syntaxError *json.SyntaxError
		var unmarshalTypeError *json.UnmarshalTypeError

		switch {
		case errors.As(err, &syntaxError):
			return fmt.Errorf("тело запроса содержит некорректный JSON (символ %d)", syntaxError.Offset)
		case errors.Is(err, io.ErrUnexpectedEOF):
			return errors.New("некорректный или неполный JSON")
		case errors.As(err, &unmarshalTypeError):
			return fmt.Errorf("неверный тип поля %q", unmarshalTypeError.Field)
		case errors.Is(err, io.EOF):
			return errors.New("тело запроса не может быть пустым")
		case err.Error() == "http: request body too large":
			return fmt.Errorf("размер тела запроса превышает лимит в %d байт", maxBytes)
		default:
			return err
		}
	}
	// Consume the complete bounded body: a second document, invalid suffix, or
	// oversized whitespace must not bypass validation after a valid first object.
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("тело запроса должно содержать ровно один JSON-документ в пределах допустимого размера")
	}

	return nil
}
