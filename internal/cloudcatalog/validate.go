package cloudcatalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image/jpeg"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	MaxPackageBytes      = 96 << 20
	maxTotalArtworkBytes = 64 << 20
	maxArtworkBytes      = 512 << 10
	maxEntries           = 8_000
)

var (
	ErrPackageTooLarge = errors.New("cloud catalog package exceeds 96 MiB")
	ErrInvalidPackage  = errors.New("invalid cloud catalog v1 package")
	ErrEntryLimit      = errors.New("cloud catalog package exceeds 8000 entries")
	ErrInvalidPath     = errors.New("invalid or duplicate cloud catalog path")
	ErrInvalidArtwork  = errors.New("invalid or missing cloud catalog JPEG artwork")
	ErrArtworkLimit    = errors.New("cloud catalog artwork exceeds the 512 KiB per-image or 64 MiB total limit")
)

type validator struct {
	*json.Decoder
	data        []byte
	paths       map[string]struct{}
	coverKeys   map[string]struct{}
	artworkKeys map[string]struct{}
}

// Validate checks a complete v1 package without retaining decoded artwork.
func Validate(data []byte) error {
	if len(data) > MaxPackageBytes {
		return ErrPackageTooLarge
	}
	if !utf8.Valid(data) {
		return ErrInvalidPackage
	}
	v := validator{
		Decoder:     json.NewDecoder(bytes.NewReader(data)),
		data:        data,
		paths:       make(map[string]struct{}),
		coverKeys:   make(map[string]struct{}),
		artworkKeys: make(map[string]struct{}),
	}
	v.UseNumber()
	if err := v.object([]string{"version", "recursive", "entries", "artwork"}, func(field string) error {
		switch field {
		case "version":
			version, err := v.integer()
			if err == nil && version == 1 {
				return nil
			}
		case "recursive":
			if value, err := v.Token(); err == nil {
				if _, ok := value.(bool); ok {
					return nil
				}
			}
		case "entries":
			return v.entries()
		case "artwork":
			return v.artwork()
		}
		return ErrInvalidPackage
	}); err != nil {
		return err
	}
	if _, err := v.Token(); err != io.EOF {
		return ErrInvalidPackage
	}
	for key := range v.coverKeys {
		if _, ok := v.artworkKeys[key]; !ok {
			return ErrInvalidArtwork
		}
	}
	return nil
}

func (v *validator) entries() error {
	if err := v.delimiter('['); err != nil {
		return err
	}
	for v.More() {
		if len(v.paths) >= maxEntries {
			return ErrEntryLimit
		}
		if err := v.object([]string{"path", "title", "tags"}, v.entryField); err != nil {
			return err
		}
	}
	return v.delimiter(']')
}

func (v *validator) entryField(field string) error {
	switch field {
	case "path":
		return v.path()
	case "title":
		return v.nonemptyString()
	case "year":
		year, err := v.integer()
		if err == nil && year > 0 {
			return nil
		}
	case "overview":
		_, err := v.string()
		return err
	case "tags":
		return v.stringArray()
	case "details":
		return v.object([]string{"number", "provider", "actors"}, v.detailsField)
	case "coverKey":
		key, err := v.string()
		if err != nil || !validArtworkKey(key) {
			return ErrInvalidArtwork
		}
		v.coverKeys[key] = struct{}{}
		return nil
	}
	return ErrInvalidPackage
}

func (v *validator) detailsField(field string) error {
	switch field {
	case "number", "provider":
		return v.nonemptyString()
	case "maker", "director":
		_, err := v.string()
		return err
	case "actors":
		return v.stringArray()
	case "releaseDate":
		date, err := v.string()
		if err == nil && len(date) == len(time.DateOnly) {
			if _, err := time.Parse(time.DateOnly, date); err == nil {
				return nil
			}
		}
	case "runtime":
		runtime, err := v.integer()
		if err == nil && runtime > 0 {
			return nil
		}
	}
	return ErrInvalidPackage
}

func (v *validator) path() error {
	if err := v.delimiter('['); err != nil {
		return ErrInvalidPath
	}
	var path strings.Builder
	for v.More() {
		component, err := v.string()
		if err != nil || !validPathComponent(component) {
			return ErrInvalidPath
		}
		if path.Len() > 0 {
			path.WriteByte('/')
		}
		path.WriteString(component)
	}
	if err := v.delimiter(']'); err != nil || path.Len() == 0 {
		return ErrInvalidPath
	}
	key := path.String()
	if _, exists := v.paths[key]; exists {
		return ErrInvalidPath
	}
	v.paths[key] = struct{}{}
	return nil
}

func validPathComponent(value string) bool {
	if value == "" || value == "." || value == ".." || strings.ContainsAny(value, "/\\") ||
		strings.ContainsFunc(value, unicode.IsControl) {
		return false
	}
	if len(value) >= 2 && value[1] == ':' {
		initial := value[0] | 0x20
		return initial < 'a' || initial > 'z'
	}
	return true
}

func (v *validator) artwork() error {
	encoding := base64.StdEncoding.Strict()
	maxEncodedBytes := encoding.EncodedLen(maxArtworkBytes)
	var buffer []byte
	var total int
	return v.object(nil, func(key string) error {
		if !validArtworkKey(key) {
			return ErrInvalidArtwork
		}
		encoded, err := v.string()
		if err != nil || strings.ContainsAny(encoded, "\r\n") {
			return ErrInvalidArtwork
		}
		if len(encoded) > maxEncodedBytes {
			return ErrArtworkLimit
		}
		if buffer == nil {
			buffer = make([]byte, encoding.DecodedLen(maxEncodedBytes))
		}
		n, err := encoding.Decode(buffer, []byte(encoded))
		if err != nil {
			return ErrInvalidArtwork
		}
		total += n
		if n > maxArtworkBytes || total > maxTotalArtworkBytes {
			return ErrArtworkLimit
		}
		if !validArtwork(key, buffer[:n]) {
			return ErrInvalidArtwork
		}
		v.artworkKeys[key] = struct{}{}
		return nil
	})
}

func validArtworkKey(key string) bool {
	if len(key) != sha256.Size*2 {
		return false
	}
	for i := range key {
		c := key[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func validArtwork(key string, data []byte) bool {
	// Read the JPEG header without allocating an image from untrusted dimensions.
	// The stored bytes must end at the JPEG end marker.
	if !bytes.HasSuffix(data, []byte{0xff, 0xd9}) {
		return false
	}
	if config, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil || config.Width == 0 || config.Height == 0 {
		return false
	}
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:]) == key
}

func (v *validator) object(required []string, field func(string) error) error {
	if err := v.delimiter('{'); err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(required))
	for v.More() {
		key, err := v.string()
		if err != nil {
			return err
		}
		if _, exists := seen[key]; exists {
			return ErrInvalidPackage
		}
		if err := field(key); err != nil {
			return err
		}
		seen[key] = struct{}{}
	}
	if err := v.delimiter('}'); err != nil {
		return err
	}
	for _, key := range required {
		if _, ok := seen[key]; !ok {
			return ErrInvalidPackage
		}
	}
	return nil
}

func (v *validator) delimiter(want json.Delim) error {
	if token, err := v.Token(); err != nil || token != want {
		return ErrInvalidPackage
	}
	return nil
}

func (v *validator) integer() (int64, error) {
	if value, err := v.Token(); err == nil {
		if number, ok := value.(json.Number); ok {
			if n, err := number.Int64(); err == nil {
				return n, nil
			}
		}
	}
	return 0, ErrInvalidPackage
}

func (v *validator) string() (string, error) {
	start := v.InputOffset()
	value, err := v.Token()
	if value, ok := value.(string); err == nil && ok {
		if !strings.ContainsRune(value, utf8.RuneError) ||
			validSurrogates(v.data[start:v.InputOffset()]) {
			return value, nil
		}
	}
	return "", ErrInvalidPackage
}

func (v *validator) nonemptyString() error {
	value, err := v.string()
	if err != nil || strings.TrimSpace(value) == "" {
		return ErrInvalidPackage
	}
	return nil
}

func (v *validator) stringArray() error {
	if err := v.delimiter('['); err != nil {
		return err
	}
	for v.More() {
		if _, err := v.string(); err != nil {
			return err
		}
	}
	return v.delimiter(']')
}

// encoding/json replaces lone UTF-16 surrogates with U+FFFD. Reject that
// lossy conversion while allowing a literal or escaped U+FFFD in a name.
func validSurrogates(token []byte) bool {
	var expectingLow bool
	for i := 0; i < len(token); i++ {
		if token[i] == '\\' {
			i++
			if token[i] == 'u' {
				// Token() already checked the required four hex digits.
				highNibble := token[i+1] | 0x20
				nextNibble := token[i+2] | 0x20
				high := highNibble == 'd' && nextNibble >= '8' && nextNibble <= 'b'
				low := highNibble == 'd' && nextNibble >= 'c' && nextNibble <= 'f'
				if low != expectingLow {
					return false
				}
				expectingLow = high
				i += 4
				continue
			}
		}
		if expectingLow {
			return false
		}
	}
	return !expectingLow
}
