package archive

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"

	"foliospace-reader/internal/domain"
	"github.com/nwaples/rardecode/v2"
)

const (
	maxRARChapters      = 256
	maxRARInnerPages    = 6_500
	maxRARInnerZIPBytes = 3 << 30
)

type RARComicChapter = domain.ComicChapter

type RARComicLayout struct {
	Pages          []domain.Page
	Chapters       []RARComicChapter
	OuterPages     int
	InnerPages     int // Readable chapter pages before byte-identical outer matches.
	DuplicatePages int // Matched against outer pages, one inner page per outer copy.
}

type rarChapter struct {
	name    string
	warning string
	pages   []rarZIPPage
}

// InspectRARComic validates images and indexes one level of ZIP/CBZ chapters.
// Recoverable ZIP errors are attached to the affected chapter.
func InspectRARComic(filename string) (RARComicLayout, error) {
	var outer []rarPage
	var chapters []rarChapter
	outerDigests := make(map[[sha256.Size]byte]int)
	var innerBudget rarZIPBudget
	err := walkRAR(filename, func(ordinal int, header *rardecode.FileHeader, reader io.Reader) (bool, error) {
		name, ok := rarRegularMember(header)
		if !ok {
			return false, nil
		}
		switch strings.ToLower(path.Ext(name)) {
		case ".zip", ".cbz":
			if len(chapters) == maxRARChapters {
				return false, rarIssue("rar_limits", "RAR comic exceeds the 256-chapter limit.")
			}
			chapter, err := inspectRARChapter(reader, rarPage{name: name, ordinal: ordinal, size: header.UnPackedSize}, &innerBudget)
			chapters = append(chapters, chapter)
			return false, err
		}
		if contentType(name) == "application/octet-stream" {
			return false, nil
		}
		if len(outer) == maxRARPages {
			return false, rarIssue("rar_limits", "RAR comic exceeds the 1,500-page outer limit.")
		}
		if header.UnPackedSize == 0 {
			return false, rarIssue("rar_invalid", "RAR comic contains an empty image page.")
		}
		page := rarPage{name: name, ordinal: ordinal, size: header.UnPackedSize}
		digest := sha256.New()
		if err := verifyRARImage(reader, page, digest); err != nil {
			return false, err
		}
		outer = append(outer, page)
		outerDigests[[sha256.Size]byte(digest.Sum(nil))]++
		return false, nil
	})
	if err != nil {
		return RARComicLayout{}, err
	}
	// Existing page coordinates use this exact order. New chapter pages
	// follow the outer prefix, even if an outer image has a chapter-like name.
	sortRAROuterPages(outer)
	layout := RARComicLayout{OuterPages: len(outer)}
	for _, page := range outer {
		layout.Pages = append(layout.Pages, domain.Page{Index: len(layout.Pages), Name: page.name})
	}
	sort.SliceStable(chapters, func(i, j int) bool {
		return compareComicNames(chapters[i].name, chapters[j].name) < 0
	})
	var failed []string
	for _, chapter := range chapters {
		info := RARComicChapter{Name: chapter.name, StartIndex: len(layout.Pages), Warning: chapter.warning}
		if chapter.warning != "" {
			failed = append(failed, fmt.Sprintf("%q: %s", chapter.name, chapter.warning))
		}
		for _, page := range chapter.pages {
			layout.InnerPages++
			if outerDigests[page.digest] > 0 {
				outerDigests[page.digest]--
				layout.DuplicatePages++
				continue
			}
			layout.Pages = append(layout.Pages, domain.Page{Index: len(layout.Pages), Name: page.locator()})
			info.PageCount++
		}
		layout.Chapters = append(layout.Chapters, info)
	}
	if len(layout.Pages) == 0 {
		if len(failed) > 0 {
			return layout, rarIssue("rar_nested_invalid", "RAR comic has no readable pages. "+failed[0])
		}
		return layout, rarIssue("rar_no_image_pages", "RAR archive has no supported image pages.")
	}
	return layout, nil
}

func rarRegularMember(header *rardecode.FileHeader) (string, bool) {
	name := strings.ReplaceAll(header.Name, "\\", "/")
	if header.IsDir || !header.Mode().IsRegular() || header.LinkType != rardecode.LinkTypeNone ||
		!fs.ValidPath(name) || isMacOSResourceForkEntry(name) {
		return "", false
	}
	return name, true
}

func sortRAROuterPages(pages []rarPage) {
	sort.SliceStable(pages, func(i, j int) bool {
		return normalizeEntryName(pages[i].name) < normalizeEntryName(pages[j].name)
	})
}

func verifyRARImage(reader io.Reader, page rarPage, digest io.Writer) error {
	// The tee precedes DecodeConfig and verification so the hash includes
	// each original encoded byte once, including bytes buffered by image readers.
	bounded := &io.LimitedReader{R: reader, N: page.size + 1}
	input := io.Reader(bounded)
	if digest != nil {
		input = io.TeeReader(input, digest)
	}
	var prefix bytes.Buffer
	metadata, err := rarImageConfig(io.TeeReader(input, &prefix), page.name)
	if err != nil {
		return err
	}
	if err := verifyRARImageDecode(io.MultiReader(&prefix, input), page.name, metadata); err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, input); err != nil {
		return err
	}
	if bounded.N != 1 {
		return rarIssue("rar_invalid", "RAR image length does not match the archive directory.")
	}
	return nil
}

// RARPageDisplayName strips the internal indexed locator from a chapter page.
func RARPageDisplayName(storedName string) string {
	if !strings.HasPrefix(storedName, rarZIPPagePrefix) {
		return storedName
	}
	ref, err := parseRARZIPPage(storedName)
	if err != nil {
		return ""
	}
	return strings.ToValidUTF8(ref.chapter.name+"/"+ref.member.name, "\uFFFD")
}

// OpenRARIndexedPage reads just the target chapter for a nested page.
// Existing outer page rows retain their previous name and ordinal semantics.
func OpenRARIndexedPage(filename string, page domain.Page) (io.ReadCloser, string, error) {
	if strings.HasPrefix(page.Name, rarZIPPagePrefix) {
		ref, err := parseRARZIPPage(page.Name)
		if err != nil {
			return nil, "", err
		}
		return openRARZIPPage(filename, ref)
	}
	outer, err := collectRARPages(filename)
	if err != nil {
		return nil, "", err
	}
	if page.Index < 0 || page.Index >= len(outer) || outer[page.Index].name != page.Name {
		return nil, "", rarIssue("rar_invalid", "RAR indexed image entry changed while reading.")
	}
	return openRARImage(filename, outer[page.Index])
}

// OpenRARIndexedCover preserves the original cover selection when outer pages
// exist. For a chapter-only comic, its first readable page supplies the cover.
func OpenRARIndexedCover(filename string, first domain.Page) (io.ReadCloser, string, error) {
	if strings.HasPrefix(first.Name, rarZIPPagePrefix) {
		return OpenRARIndexedPage(filename, first)
	}
	return openRAROuterCover(filename)
}

// RARIndexedCoverInfo mirrors OpenRARIndexedCover for cover resize decisions.
func RARIndexedCoverInfo(filename string, first domain.Page) (CoverMetadata, error) {
	if !strings.HasPrefix(first.Name, rarZIPPagePrefix) {
		_, cover, err := rarCover(filename)
		return cover, err
	}
	ref, err := parseRARZIPPage(first.Name)
	if err != nil {
		return CoverMetadata{}, err
	}
	_, config, err := readRARZIPPage(filename, ref)
	if err != nil {
		return CoverMetadata{}, err
	}
	name := RARPageDisplayName(first.Name)
	metadata := CoverMetadata{Name: name, FirstName: name, ContentType: config.mediaType}
	if metadata.ContentType == "image/jpeg" {
		metadata.JPEGWidth, metadata.JPEGHeight = config.config.Width, config.config.Height
	}
	return metadata, nil
}

func compareComicNames(left, right string) int {
	left, right = normalizeEntryName(left), normalizeEntryName(right)
	for len(left) > 0 && len(right) > 0 {
		if isComicNameDigit(left[0]) && isComicNameDigit(right[0]) {
			leftDigits, rightDigits := comicNameDigitRun(left), comicNameDigitRun(right)
			leftValue := strings.TrimLeft(leftDigits, "0")
			rightValue := strings.TrimLeft(rightDigits, "0")
			if order := cmp.Compare(len(leftValue), len(rightValue)); order != 0 {
				return order
			}
			if order := strings.Compare(leftValue, rightValue); order != 0 {
				return order
			}
			left, right = left[len(leftDigits):], right[len(rightDigits):]
			continue
		}
		if order := cmp.Compare(left[0], right[0]); order != 0 {
			return order
		}
		left, right = left[1:], right[1:]
	}
	return cmp.Compare(len(left), len(right))
}

func comicNameDigitRun(value string) string {
	index := 0
	for index < len(value) && isComicNameDigit(value[index]) {
		index++
	}
	return value[:index]
}

func isComicNameDigit(ch byte) bool { return ch >= '0' && ch <= '9' }

func isRARNoOuterPages(err error) bool {
	var issue *BookFileIssue
	return errors.As(err, &issue) && issue.Code == "rar_no_image_pages"
}
