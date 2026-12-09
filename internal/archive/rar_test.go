package archive

import (
	"errors"
	"image"
	"path/filepath"
	"strings"
	"testing"
)

// These independently verified, synthetic archives contain no third-party images.
func TestRARComicArchive(t *testing.T) {
	for _, name := range []string{"Fixture RAR4.rar", "Fixture RAR5.rar", "Fixture CBR.CBR", "Synthetic RAR4 links.rar", "Synthetic RAR5 links.cbr"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("testdata", "rar", name)
			if err := ValidateBookFile(path, filepath.Ext(path)); err != nil {
				t.Fatal(err)
			}
			pages, err := ListPages(path)
			if err != nil {
				t.Fatal(err)
			}
			names := []string{"chapter/1.png", "chapter/10.png", "chapter/2.png"}
			if strings.Contains(name, "links") {
				names = []string{"chapter/3.png"}
			}
			if len(pages) != len(names) {
				t.Fatalf("pages = %+v, want %v", pages, names)
			}
			for index, page := range pages {
				if page.Index != index || page.Name != names[index] {
					t.Fatalf("page %d = %+v, want %q", index, page, names[index])
				}
				body, mediaType, err := OpenPage(path, index)
				if err != nil {
					t.Fatal(err)
				}
				_, _, decodeErr := image.Decode(body)
				body.Close()
				if mediaType != "image/png" || decodeErr != nil {
					t.Fatalf("page %d: type %q, decode error %v", index, mediaType, decodeErr)
				}
			}
			cover, err := CoverInfo(path)
			if err != nil || cover.Name != names[0] || cover.FirstName != names[0] {
				t.Fatalf("cover = %+v, err %v, want %q", cover, err, names[0])
			}
			body, mediaType, err := OpenCover(path)
			if err != nil {
				t.Fatal(err)
			}
			defer body.Close()
			if _, _, err := image.Decode(body); err != nil || mediaType != "image/png" {
				t.Fatalf("cover type %q, decode error %v", mediaType, err)
			}
		})
	}
}

func TestRARRejectedInputs(t *testing.T) {
	cases := map[string]string{
		"Reject encrypted headers.cbr": "rar_encrypted",
		"Reject encrypted image.rar":   "rar_encrypted",
		"Reject entry limit.rar":       "rar_limits",
		"Reject image size.rar":        "rar_limits",
		"Reject invalid signature.cbr": "rar_invalid",
		"Reject no images.rar":         "rar_no_image_pages",
		"Reject page limit.rar":        "rar_limits",
		"Reject split.part1.rar":       "rar_multivolume",
		"Reject split.part2.rar":       "rar_multivolume",
		"Reject truncated.cbr":         "rar_invalid",
	}
	for name, code := range cases {
		t.Run(name, func(t *testing.T) {
			err := ValidateBookFile(filepath.Join("testdata", "rar", name), filepath.Ext(name))
			var issue *BookFileIssue
			if !errors.As(err, &issue) || issue.Code != code {
				t.Fatalf("error = %#v, want %q", err, code)
			}
		})
	}
}
