package httpapi

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
)

// readMultipart enforces total size and unique parts for uploads; callbacks write their own failures, with optional tooLarge handling for multipart overhead.
func (s *server) readMultipart(
	w http.ResponseWriter, r *http.Request, maxBody int64, tooLarge func(),
	readPart func(name string, part *multipart.Part) bool,
) bool {
	reader, ok := s.multipartReader(w, r, maxBody)
	if !ok {
		return false
	}
	seen := map[string]bool{}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return true
		}
		var bodyTooLarge *http.MaxBytesError
		if errors.As(err, &bodyTooLarge) && tooLarge != nil {
			tooLarge()
			return false
		}
		if err != nil {
			s.invalidRequest(w, "The request body is not valid multipart/form-data.")
			return false
		}
		name := part.FormName()
		if seen[name] {
			s.invalidRequest(w, "Each part may be sent only once.")
			return false
		}
		seen[name] = true
		if !readPart(name, part) {
			return false
		}
	}
}

// multipartReader checks the content type and caps the body at maxBody, writing the failure itself.
func (s *server) multipartReader(w http.ResponseWriter, r *http.Request, maxBody int64) (*multipart.Reader, bool) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		s.invalidRequest(w, "Content-Type must be multipart/form-data.")
		return nil, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	reader, err := r.MultipartReader()
	if err != nil {
		s.invalidRequest(w, "The request body is not valid multipart/form-data.")
		return nil, false
	}
	return reader, true
}

// Empty parts return non-nil empty bytes; unreadable or oversized parts return false.
func readPart(part io.Reader, limit int64) ([]byte, bool) {
	data, err := io.ReadAll(io.LimitReader(part, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, false
	}
	if data == nil {
		data = []byte{}
	}
	return data, true
}
