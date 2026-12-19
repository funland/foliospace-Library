package cloudcatalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"strings"
	"testing"
)

func TestValidatePackage(t *testing.T) {
	data := testJPEG(t)
	key := fmt.Sprintf("%x", sha256.Sum256(data))
	body := fmt.Sprintf(
		`{"artwork":{"%s":"%s"},"entries":[`+
			`{"path":["目录","Film 2D 1.mkv"],"title":"人工标题","year":2026,"overview":"线索\n文字","tags":["剧情"],"details":{"number":"abc-1","provider":"local","releaseDate":"2024-02-29","actors":["主演"],"maker":"制作","director":"导演","runtime":90},"coverKey":"%s"},`+
			`{"path":["目录","Film 3D 2.mkv"],"title":"同片","tags":[],"coverKey":"%s"},`+
			`{"path":["file %%2E \ufffd \ud83d\ude00.mkv"],"title":"路径使用文字","tags":[]}],"recursive":true,"version":1}`,
		key, base64.StdEncoding.EncodeToString(data), key, key)
	if err := Validate([]byte(body)); err != nil {
		t.Fatalf("valid package: %v", err)
	}
}

func TestValidateRejectsInvalidFields(t *testing.T) {
	const empty = `{"version":1,"recursive":false,"entries":[],"artwork":{}}`
	entry := func(value string) string { return testPackage(value, "") }
	cases := map[string]string{
		"object required":       "[]",
		"version required":      strings.Replace(empty, `"version":1,`, "", 1),
		"version current":       strings.Replace(empty, `"version":1`, `"version":2`, 1),
		"version integer":       strings.Replace(empty, `"version":1`, `"version":1.0`, 1),
		"field case":            strings.Replace(empty, `"version"`, `"Version"`, 1),
		"top-level duplicate":   strings.Replace(empty, `"version":1`, `"version":1,"\u0076ersion":1`, 1),
		"top-level unknown":     strings.Replace(empty, `"version":1`, `"version":1,"baseURL":"https://private.invalid/"`, 1),
		"recursive required":    strings.Replace(empty, `"recursive":false,`, "", 1),
		"recursive strict bool": strings.Replace(empty, `"recursive":false`, `"recursive":"false"`, 1),
		"entries required":      strings.Replace(empty, `"entries":[],`, "", 1),
		"entries null":          strings.Replace(empty, `"entries":[]`, `"entries":null`, 1),
		"artwork required":      strings.Replace(empty, `,"artwork":{}`, "", 1),
		"artwork null":          strings.Replace(empty, `"artwork":{}`, `"artwork":null`, 1),
		"trailing JSON":         empty + " {}",
		"trailing garbage":      empty + " not JSON",
		"invalid UTF-8":         "{{" + string([]byte{0xff}),
		"null entry":            entry("null"),
		"missing path":          entry(`{"title":"Movie","tags":[]}`),
		"missing title":         entry(`{"path":["safe"],"tags":[]}`),
		"missing tags":          entry(`{"path":["safe"],"title":"Movie"}`),
		"empty title":           entry(`{"path":["safe"],"title":" ","tags":[]}`),
		"string array item":     entry(`{"path":["safe"],"title":"Movie","tags":[null]}`),
		"optional null":         entry(`{"path":["safe"],"title":"Movie","tags":[],"overview":null}`),
		"nested duplicate":      entry(`{"path":["safe"],"title":"Play","title":"Movie","tags":[]}`),
		"unknown field":         entry(`{"path":["safe"],"title":"Movie","tags":[],"providerIDs":{}}`),
		"year integer":          entry(`{"path":["safe"],"title":"Movie","tags":[],"year":"2026"}`),
		"year positive":         entry(`{"path":["safe"],"title":"Movie","tags":[],"year":-1}`),
		"overview string":       entry(`{"path":["safe"],"title":"Movie","tags":[],"overview":{"text":"leak"}}`),
		"details unknown":       entry(`{"path":["safe"],"title":"Movie","tags":[],"details":{"number":"A-1","provider":"local","actors":[],"posterURL":"https://private.invalid/"}}`),
		"details missing":       entry(`{"path":["safe"],"title":"Movie","tags":[],"details":{"number":"A-1","actors":[]}}`),
		"actors required":       entry(`{"path":["safe"],"title":"Movie","tags":[],"details":{"number":"A-1","provider":"local"}}`),
		"invalid release date":  entry(`{"path":["safe"],"title":"Movie","tags":[],"details":{"number":"A-1","provider":"local","actors":[],"releaseDate":"2023-02-29"}}`),
		"runtime integer":       entry(`{"path":["safe"],"title":"Movie","tags":[],"details":{"number":"A-1","provider":"local","actors":[],"runtime":1.5}}`),
		"malformed unicode":     entry(`{"path":["safe"],"title":"\udf00","tags":[]}`),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if err := Validate([]byte(body)); !errors.Is(err, ErrInvalidPackage) {
				t.Fatalf("got %v, want ErrInvalidPackage", err)
			}
		})
	}
}

func TestValidateRejectsInvalidPaths(t *testing.T) {
	for _, path := range []string{
		`"relative.mp4"`, "[]", "[null]", `[""]`, `["."]`, `["child",".."]`, `["/path"]`, `["child/file"]`,
		`["\\server\\share"]`, `["C:secret"]`, `["smb://host/folder"]`, `["nul\u0000"]`, `["line\nfeed"]`,
		`["bad \ud800"]`, `["bad \ud800\\udc00"]`, `["bad \ud800\ud800\udc00"]`,
	} {
		t.Run(path, func(t *testing.T) {
			entry := fmt.Sprintf(`{"path":%s,"title":"Movie","tags":[]}`, path)
			if err := Validate([]byte(testPackage(entry, ""))); !errors.Is(err, ErrInvalidPath) {
				t.Fatalf("got %v, want ErrInvalidPath", err)
			}
		})
	}

	first := `{"path":["Movie.mkv"],"title":"Original","tags":[]}`
	duplicate := `{"path":["\u004dovie.mkv"],"title":"Other","tags":[]}`
	if err := Validate([]byte(testPackage(first+","+duplicate, ""))); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("duplicate path: got %v, want ErrInvalidPath", err)
	}
}

func TestValidateRejectsInvalidArtwork(t *testing.T) {
	data := testJPEG(t)
	key := fmt.Sprintf("%x", sha256.Sum256(data))
	valid := base64.StdEncoding.EncodeToString(data)
	notJPEG := []byte("not jpeg")
	truncated := data[:len(data)-2]
	trailing := append(append([]byte(nil), data...), "other data"...)
	cases := map[string]string{
		"invalid key":     fmt.Sprintf("%q:%q", "file.jpg", valid),
		"uppercase key":   fmt.Sprintf("%q:%q", strings.ToUpper(key), valid),
		"invalid base64":  fmt.Sprintf("%q:%q", key, "?"),
		"base64 newline":  fmt.Sprintf("%q:%q", key, valid[:4]+"\n"+valid[4:]),
		"hash mismatch":   fmt.Sprintf("%q:%q", fmt.Sprintf("%x", sha256.Sum256(notJPEG)), valid),
		"wrong file type": artworkField(notJPEG),
		"truncated JPEG":  artworkField(truncated),
		"trailing bytes":  artworkField(trailing),
	}
	for name, artwork := range cases {
		t.Run(name, func(t *testing.T) {
			if err := Validate([]byte(testPackage("", artwork))); !errors.Is(err, ErrInvalidArtwork) {
				t.Fatalf("got %v, want ErrInvalidArtwork", err)
			}
		})
	}
	entry := fmt.Sprintf(`{"path":["safe"],"title":"Movie","tags":[],"coverKey":%q}`, key)
	if err := Validate([]byte(testPackage(entry, ""))); !errors.Is(err, ErrInvalidArtwork) {
		t.Fatalf("missing cover: got %v, want ErrInvalidArtwork", err)
	}
	duplicate := fmt.Sprintf("%q:%q,%q:%q", key, valid, key, valid)
	if err := Validate([]byte(testPackage("", duplicate))); !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("duplicate artwork: got %v, want ErrInvalidPackage", err)
	}
}

func TestValidateEntryAndPackageLimits(t *testing.T) {
	var entries strings.Builder
	for i := 0; i < maxEntries; i++ {
		if i > 0 {
			entries.WriteByte(',')
		}
		fmt.Fprintf(&entries, `{"path":["movie-%d.mp4"],"title":"Movie","tags":[]}`, i)
	}
	if err := Validate([]byte(testPackage(entries.String(), ""))); err != nil {
		t.Fatalf("entry count at limit: %v", err)
	}
	entries.WriteString(`,{"path":["one-more"],"title":"Movie","tags":[]}`)
	if err := Validate([]byte(testPackage(entries.String(), ""))); !errors.Is(err, ErrEntryLimit) {
		t.Fatalf("entry count above limit: got %v, want ErrEntryLimit", err)
	}
	if err := Validate(make([]byte, MaxPackageBytes+1)); !errors.Is(err, ErrPackageTooLarge) {
		t.Fatalf("package limit: got %v, want ErrPackageTooLarge", err)
	}
}

func TestValidateArtworkLimits(t *testing.T) {
	jpg := testJPEG(t)
	extra := padJPEG(jpg, maxArtworkBytes+1)
	if err := Validate([]byte(testPackage("", artworkField(extra)))); !errors.Is(err, ErrArtworkLimit) {
		t.Fatalf("single artwork above limit: got %v, want ErrArtworkLimit", err)
	}

	var body bytes.Buffer
	count := maxTotalArtworkBytes / maxArtworkBytes
	body.Grow((count + 1) * (base64.StdEncoding.EncodedLen(maxArtworkBytes) + 70))
	body.WriteString(`{"version":1,"recursive":false,"entries":[],"artwork":{`)
	data := padJPEG(jpg, maxArtworkBytes)
	for i := 0; i < count; i++ {
		if i > 0 {
			body.WriteByte(',')
		}
		data[6] = byte(i)
		body.WriteString(artworkField(data))
	}
	end := body.Len()
	body.WriteString("}}")
	if err := Validate(body.Bytes()); err != nil {
		t.Fatalf("artwork at both limits: %v", err)
	}
	body.Truncate(end)
	data[6] = byte(count)
	body.WriteByte(',')
	body.WriteString(artworkField(data))
	body.WriteString("}}")
	if err := Validate(body.Bytes()); !errors.Is(err, ErrArtworkLimit) {
		t.Fatalf("cumulative artwork above limit: got %v, want ErrArtworkLimit", err)
	}
}

func testPackage(entries, artwork string) string {
	return fmt.Sprintf(`{"version":1,"recursive":false,"entries":[%s],"artwork":{%s}}`, entries, artwork)
}

func testJPEG(t *testing.T) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if err := jpeg.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

// A synthetic JPEG with APP2 padding allows exercising size boundaries
// while keeping pixel dimensions tiny and encoding work constant.
func padJPEG(jpg []byte, size int) []byte {
	padded := make([]byte, 0, size)
	padded = append(padded, jpg[:2]...)
	remaining := size - len(jpg)
	for remaining > 0 {
		length := min(remaining, 65537)
		if remaining-length > 0 && remaining-length < 4 {
			length -= 4
		}
		padded = append(padded, 0xff, 0xe2)
		padded = binary.BigEndian.AppendUint16(padded, uint16(length-2))
		padded = append(padded, make([]byte, length-4)...)
		remaining -= length
	}
	return append(padded, jpg[2:]...)
}

func artworkField(data []byte) string {
	return fmt.Sprintf("%q:%q", fmt.Sprintf("%x", sha256.Sum256(data)), base64.StdEncoding.EncodeToString(data))
}
