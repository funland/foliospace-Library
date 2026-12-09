package archive

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectRARComicUnreadableSources(t *testing.T) {
	for _, sample := range []struct {
		code string
		data []byte
	}{
		{"empty_file", nil},
		{"zero_filled_file", make([]byte, 128<<10)},
	} {
		t.Run(sample.code, func(t *testing.T) {
			filename := filepath.Join(t.TempDir(), "empty.cbr")
			if err := os.WriteFile(filename, sample.data, 0600); err != nil {
				t.Fatal(err)
			}
			_, err := InspectRARComic(filename)
			var issue *BookFileIssue
			if !errors.As(err, &issue) || issue.Code != sample.code {
				t.Fatalf("InspectRARComic: %v, want %s", err, sample.code)
			}
		})
	}
}

func TestReadRARZIPDirectoryRejectsFalseCountsAndBoundaries(t *testing.T) {
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	if _, err := writer.Create("chapter/1.jpg"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	original := data.Bytes()
	if entries, err := readRARZIPDirectory(bytes.NewReader(original), int64(len(original))); err != nil || len(entries) != 1 {
		t.Fatalf("ordinary ZIP directory: %v, error %v", entries, err)
	}
	end := len(original) - 22
	central := int(binary.LittleEndian.Uint32(original[end+16:]))
	for _, sample := range []struct {
		name   string
		change func([]byte)
	}{
		{"forged zero members", func(zipData []byte) {
			binary.LittleEndian.PutUint16(zipData[end+8:], 0)
			binary.LittleEndian.PutUint16(zipData[end+10:], 0)
		}},
		{"overlong record", func(zipData []byte) {
			binary.LittleEndian.PutUint16(zipData[central+28:], 65535)
		}},
		{"split disk", func(zipData []byte) {
			binary.LittleEndian.PutUint16(zipData[end+4:], 1)
		}},
	} {
		t.Run(sample.name, func(t *testing.T) {
			corrupt := bytes.Clone(original)
			sample.change(corrupt)
			if entries, err := readRARZIPDirectory(bytes.NewReader(corrupt), int64(len(corrupt))); err == nil {
				t.Fatalf("unexpected entries %v", entries)
			}
		})
	}
}

func TestRARZIPPageLocatorPreservesRawPath(t *testing.T) {
	ref := rarZIPPage{
		chapter: rarPage{name: "章节 10.ZIP", ordinal: 1, size: 4096},
		member:  rarPage{name: "image\xff.png", ordinal: 4, size: 99},
		digest:  [32]byte{1, 2, 3},
	}
	locator := ref.locator()
	page, err := parseRARZIPPage(locator)
	if err != nil || page != ref {
		t.Fatalf("located %#v, error %v, want %#v", page, err, ref)
	}
	if display := RARPageDisplayName(locator); display != "章节 10.ZIP/image\uFFFD.png" {
		t.Fatalf("rendered name %q", display)
	}
}

func TestInspectRARChapterReportsTruncatedOuterMember(t *testing.T) {
	chapter := rarPage{name: "chapters/2.cbz", size: 100}
	_, err := inspectRARChapter(strings.NewReader("too short"), chapter, &rarZIPBudget{})
	var issue *BookFileIssue
	if !errors.As(err, &issue) || issue.Code != "rar_invalid" || !strings.Contains(issue.Message, chapter.name) {
		t.Fatalf("error = %v, want fatal RAR error naming %q", err, chapter.name)
	}
}

func TestCollectRARZIPPagesCombinedLimits(t *testing.T) {
	var pixels bytes.Buffer
	if err := png.Encode(&pixels, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	chapter := rarPage{name: "chapter.zip"}
	files := zipChapterImage(t, pixels.Bytes())
	remaining := rarZIPBudget{
		members:    maxRARZIPAllChapterMembers - 1,
		pages:      maxRARInnerPages - 1,
		unpacked:   maxRARInnerZIPBytes - files[0].UncompressedSize64,
		compressed: maxRARInnerZIPBytes - files[0].CompressedSize64,
	}
	t.Run("past the previous page limit", func(t *testing.T) {
		budget := rarZIPBudget{members: 2500, pages: 2500}
		pages, warning, err := collectRARZIPPages(chapter, files, &budget)
		if err != nil || warning != "" || len(pages) != 1 {
			t.Fatalf("received %d pages after the previous page limit, warning %q, error %v", len(pages), warning, err)
		}
	})
	t.Run("exact limits", func(t *testing.T) {
		budget := remaining
		pages, warning, err := collectRARZIPPages(chapter, files, &budget)
		if err != nil || warning != "" || len(pages) != 1 {
			t.Fatalf("received %d pages at the limits, warning %q, error %v", len(pages), warning, err)
		}
	})
	for _, sample := range []struct {
		name   string
		budget rarZIPBudget
		limit  string
	}{
		{"excess page", rarZIPBudget{pages: maxRARInnerPages}, "page ZIP chapter limit"},
		{"excess compressed byte", rarZIPBudget{compressed: remaining.compressed + 1}, "compressed ZIP chapter data limit"},
		{"excess unpacked byte", rarZIPBudget{unpacked: remaining.unpacked + 1}, "unpacked ZIP chapter data limit"},
		{"excess directory member", rarZIPBudget{members: maxRARZIPAllChapterMembers}, "ZIP chapter member limit"},
	} {
		t.Run(sample.name, func(t *testing.T) {
			_, _, err := collectRARZIPPages(chapter, files, &sample.budget)
			var issue *BookFileIssue
			if !errors.As(err, &issue) || issue.Code != "rar_nested_chapter" || !strings.Contains(issue.Message, sample.limit) {
				t.Fatalf("error %v, want the %s", err, sample.limit)
			}
		})
	}
	t.Run("failed image still consumes reserved decoding work", func(t *testing.T) {
		badImage := bytes.Clone(pixels.Bytes())
		badImage[0] = 0
		files := zipChapterImage(t, badImage)
		budget := remaining
		pages, warning, err := collectRARZIPPages(chapter, files, &budget)
		if err != nil || len(pages) != 0 || !strings.Contains(warning, "Cannot read ZIP image") {
			t.Fatalf("invalid PNG returned %d pages, warning %q, error %v", len(pages), warning, err)
		}
		want := rarZIPBudget{
			members:    maxRARZIPAllChapterMembers,
			pages:      maxRARInnerPages,
			unpacked:   maxRARInnerZIPBytes,
			compressed: maxRARInnerZIPBytes,
		}
		if budget != want {
			t.Fatalf("budget %+v after failing to read a member, want %+v", budget, want)
		}
	})
}

func TestRARZIPChapterRetainsPagesAroundCorruptMembers(t *testing.T) {
	var pixels bytes.Buffer
	if err := png.Encode(&pixels, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	original := pixels.Bytes()
	crc := crc32.ChecksumIEEE(original)
	const name = "chapter.zip"
	var chapter bytes.Buffer
	writer := zip.NewWriter(&chapter)
	for _, sample := range []struct {
		name string
		data []byte
		crc  uint32
	}{
		{"1.png", original, crc},
		{"2.png", []byte("not PNG and wrong CRC"), 0},
		{"3.png", original, crc},
		{"4.png", nil, 0},
	} {
		header := zip.FileHeader{
			Name:               sample.name,
			Method:             zip.Store,
			CRC32:              sample.crc,
			CompressedSize64:   uint64(len(sample.data)),
			UncompressedSize64: uint64(len(sample.data)),
		}
		member, err := writer.CreateRaw(&header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := member.Write(sample.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	archive := filepath.Join(t.TempDir(), "partial.cbr")
	if err := os.WriteFile(archive, storedRAR4Chapter(name, chapter.Bytes()), 0600); err != nil {
		t.Fatal(err)
	}
	layout, err := InspectRARComic(archive)
	if err != nil || len(layout.Chapters) != 1 || len(layout.Pages) != 2 {
		t.Fatalf("layout = %+v, error %v", layout, err)
	}
	info := layout.Chapters[0]
	if info.PageCount != 2 || !strings.Contains(info.Warning, "skipped 2 image page(s)") ||
		!strings.Contains(info.Warning, `Cannot read ZIP image "2.png": ZIP member checksum mismatch (CRC32).`) {
		t.Fatalf("chapter = %+v", info)
	}
	for index, ordinal := range []int{0, 2} {
		locator, err := parseRARZIPPage(layout.Pages[index].Name)
		if err != nil || locator.member.ordinal != ordinal || locator.digest != sha256.Sum256(original) {
			t.Fatalf("page %d locator = %+v, error %v", index, locator, err)
		}
		body, mime, err := OpenRARIndexedPage(archive, layout.Pages[index])
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(body)
		body.Close()
		if err != nil || mime != "image/png" || !bytes.Equal(got, original) {
			t.Fatalf("page %d original changed, MIME %s, error %v", index, mime, err)
		}
	}
}

func storedRAR4Chapter(name string, data []byte) []byte {
	var archive bytes.Buffer
	archive.WriteString("Rar!\x1a\x07\x00")
	header := func(kind byte, flags uint16, body []byte) {
		block := []byte{kind}
		block = binary.LittleEndian.AppendUint16(block, flags)
		block = binary.LittleEndian.AppendUint16(block, uint16(7+len(body)))
		block = append(block, body...)
		archive.Write(binary.LittleEndian.AppendUint16(nil, uint16(crc32.ChecksumIEEE(block))))
		archive.Write(block)
	}
	header(0x73, 0, make([]byte, 6))
	file := binary.LittleEndian.AppendUint32(nil, uint32(len(data)))
	file = binary.LittleEndian.AppendUint32(file, uint32(len(data)))
	file = append(file, 3) // Unix
	file = binary.LittleEndian.AppendUint32(file, crc32.ChecksumIEEE(data))
	file = binary.LittleEndian.AppendUint32(file, 0) // Unset DOS timestamp.
	file = append(file, 20, 0x30)                    // RAR v2.0, stored.
	file = binary.LittleEndian.AppendUint16(file, uint16(len(name)))
	file = binary.LittleEndian.AppendUint32(file, 0o100644)
	header(0x74, 0x8000, append(file, name...))
	archive.Write(data)
	header(0x7b, 0, nil)
	return archive.Bytes()
}

func TestInspectRARZIPChapterDistinguishesArchiveAndImageFailures(t *testing.T) {
	original := zipChapterImageBytes(t, []byte("not a supported image"))
	end := len(original) - 22
	central := int(binary.LittleEndian.Uint32(original[end+16:]))
	for _, sample := range []struct {
		name   string
		change func([]byte)
		want   string
	}{
		{"valid archive, invalid image", func([]byte) {}, "RAR comic page is not a readable JPEG, PNG, WebP, or GIF image."},
		{"invalid local header", func(data []byte) { data[0] = 0 }, "ZIP member header or declared size is invalid."},
		{"short member", func(data []byte) { binary.LittleEndian.PutUint32(data[central+24:], 60) }, "ZIP member is truncated (unexpected EOF)."},
		{"split archive", func(data []byte) { binary.LittleEndian.PutUint16(data[end+4:], 1) }, "Split or ZIP64 chapter directories are unsupported."},
	} {
		t.Run(sample.name, func(t *testing.T) {
			data := bytes.Clone(original)
			sample.change(data)
			chapter := rarPage{name: "invalid.cbz", size: int64(len(data))}
			result, err := inspectRARChapter(bytes.NewReader(data), chapter, &rarZIPBudget{})
			if err != nil || len(result.pages) != 0 || !strings.Contains(result.warning, sample.want) {
				t.Fatalf("chapter = %+v, error %v, want %q", result, err, sample.want)
			}
		})
	}
}

func zipChapterImage(t *testing.T, data []byte) []*zip.File {
	t.Helper()
	source := zipChapterImageBytes(t, data)
	files, err := readRARZIPDirectory(bytes.NewReader(source), int64(len(source)))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func zipChapterImageBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	member, err := writer.CreateHeader(&zip.FileHeader{Name: "1.png", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := member.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}
