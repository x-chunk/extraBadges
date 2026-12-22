package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

// MaxBodyBytes caps every request body unless an endpoint says otherwise.
const MaxBodyBytes = 64 << 10

// Decode reads a JSON body of at most maxBytes into dst.
func Decode(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		return UnsupportedMediaType()
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return decodeError(err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err != nil {
			return decodeError(err)
		}
		return InvalidRequest("unexpected data after the JSON body")
	}
	return nil
}

func decodeError(err error) error {
	var (
		tooLarge  *http.MaxBytesError
		wrongType *json.UnmarshalTypeError
	)
	switch {
	case errors.As(err, &tooLarge):
		return TooLarge(fmt.Sprintf("the body is over %d bytes", tooLarge.Limit))
	case errors.As(err, &wrongType) && wrongType.Field != "":
		return InvalidRequest("%s: wrong type", wrongType.Field)
	}
	// encoding/json has no typed error for unknown fields.
	if msg, ok := strings.CutPrefix(err.Error(), "json: "); ok && strings.HasPrefix(msg, "unknown field") {
		return InvalidRequest("%s", msg)
	}
	return InvalidRequest("malformed JSON body")
}

// WriteJSON sends v with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode response: %w", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// The status line is out, so a failed write can only mean a gone client.
	_, _ = w.Write(append(body, '\n'))
	return nil
}

// PathUserID parses the {user_id} path segment.
func PathUserID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("user_id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, InvalidRequest("user_id: must be a positive integer")
	}
	return id, nil
}
