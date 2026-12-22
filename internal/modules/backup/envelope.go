package backup

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"unicode/utf8"

	"go.mauve.xchunk.org/orbit/internal/httpx"
	"go.mauve.xchunk.org/orbit/internal/settings"
)

const (
	envelopeVersion     = 1
	maxEncryptionBytes  = 2 << 10
	maxVersionNameChars = 64
)

var schemeName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// envelope is what clients send and get back. The server never looks inside
// Data, and keeps Encryption whole for schemes it knows nothing about.
type envelope struct {
	Version    int               `json:"envelope_version"`
	WrittenBy  *settings.Version `json:"written_by"`
	Encryption json.RawMessage   `json:"encryption"`
	Data       *string           `json:"data"`
}

// open validates the envelope and returns it ready to store.
func (e envelope) open(maxDataBytes int) (record, error) {
	if e.Version != envelopeVersion {
		return record{}, httpx.InvalidRequest("envelope_version: must be %d", envelopeVersion)
	}
	if e.WrittenBy == nil {
		return record{}, httpx.InvalidRequest("written_by: required")
	}
	if e.WrittenBy.Code <= 0 {
		return record{}, httpx.InvalidRequest("written_by.version_code: must be positive")
	}
	if n := utf8.RuneCountInString(e.WrittenBy.Name); n == 0 || n > maxVersionNameChars {
		return record{}, httpx.InvalidRequest("written_by.version_name: must be 1 to %d characters", maxVersionNameChars)
	}
	scheme, err := encryptionScheme(e.Encryption)
	if err != nil {
		return record{}, err
	}
	if e.Data == nil || *e.Data == "" {
		return record{}, httpx.InvalidRequest("data: required")
	}
	data, err := base64.StdEncoding.DecodeString(*e.Data)
	if err != nil {
		return record{}, httpx.InvalidRequest("data: must be standard base64 with padding")
	}
	if len(data) > maxDataBytes {
		return record{}, httpx.TooLarge(fmt.Sprintf("data: over %d bytes", maxDataBytes))
	}
	return record{
		meta: meta{
			DataBytes:        int64(len(data)),
			EnvelopeVersion:  e.Version,
			EncryptionScheme: scheme,
			WrittenBy:        *e.WrittenBy,
		},
		encryption: e.Encryption,
		data:       data,
	}, nil
}

func encryptionScheme(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", httpx.InvalidRequest("encryption: required")
	}
	if len(raw) > maxEncryptionBytes {
		return "", httpx.TooLarge(fmt.Sprintf("encryption: over %d bytes", maxEncryptionBytes))
	}
	// A map, because struct fields would also match "Scheme".
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return "", httpx.InvalidRequest("encryption: must be an object")
	}
	var scheme string
	if err := json.Unmarshal(fields["scheme"], &scheme); err != nil || !schemeName.MatchString(scheme) {
		return "", httpx.InvalidRequest("encryption.scheme: must match %s", schemeName)
	}
	return scheme, nil
}
