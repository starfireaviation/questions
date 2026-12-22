package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

// noStore as a maxAge means the response must not be cached.
const noStore = -1

// writeJSON sends v. With a maxAge it also sends an ETag, and an empty 304 to
// a client that already has this exact body.
func writeJSON(w http.ResponseWriter, r *http.Request, v any, maxAge int) {
	body, err := json.Marshal(v)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not encode the response")
		return
	}
	writeBody(w, r, append(body, '\n'), "application/json; charset=utf-8", maxAge)
}

func writeBody(w http.ResponseWriter, r *http.Request, body []byte, contentType string, maxAge int) {
	h := w.Header()
	if maxAge == noStore {
		h.Set("Cache-Control", "no-store")
	} else {
		sum := sha256.Sum256(body)
		etag := `"` + hex.EncodeToString(sum[:12]) + `"`
		h.Set("ETag", etag)
		h.Set("Cache-Control", "public, max-age="+strconv.Itoa(maxAge))
		h.Set("Vary", "Accept-Encoding")
		if matchesETag(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}

func matchesETag(header, etag string) bool {
	for t := range strings.SplitSeq(header, ",") {
		t = strings.TrimSpace(t)
		if t == "*" || strings.TrimPrefix(t, "W/") == etag {
			return true
		}
	}
	return false
}

type errorBody struct {
	Error string `json:"error"`
}

// writeError sends {"error": msg}, never cached.
func writeError(w http.ResponseWriter, status int, msg string) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorBody{Error: msg})
}

// readJSON decodes a request body of at most limit bytes into v, and reports
// whether it could; if not, it has already answered.
func readJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "send JSON, with Content-Type: application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		if _, extra := dec.Token(); extra != io.EOF {
			err = errors.New("there is more after the JSON value")
		}
	}
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("the body is larger than %d bytes", limit))
		return false
	case err != nil:
		writeError(w, http.StatusBadRequest, "the body isn't the JSON expected: "+strings.TrimPrefix(err.Error(), "json: "))
		return false
	}
	return true
}
