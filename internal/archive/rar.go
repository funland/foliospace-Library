package archive

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"

	"foliospace-reader/internal/imagecodec"

	"github.com/nwaples/rardecode/v2"
)

const (
	maxRARArchiveBytes     int64 = 2 << 30
	maxRARUnpackedBytes    int64 = 3 << 30
	maxRARMislabeledPixels       = 36_000_000
	maxRAREntryBytes             = 32 << 20
	maxRARHeaderBytes            = 1 << 20
	maxRARPagePixels             = 100_000_000
	maxRARPageEdge               = 32768
	maxRAREntries                = 4096
	maxRARPages                  = 1500
	maxRARDictionary             = 32 << 20
)

// Decoder dictionaries and buffered responses have separate limits. Cover
// metadata can be read while an open cover body is waiting to be served.
var rarDecoders = make(chan struct{}, 2)
var rarBodies = make(chan struct{}, 4)

// Full decoding of mismatched images is serialized so that the expanded
// archive budget never increases concurrent pixel allocations.
var rarMislabeledDecodes = make(chan struct{}, 1)

type rarPage struct {
	name    string
	ordinal int
	size    int64
}

type rarImageMetadata struct {
	config    imagecodec.Config
	mediaType string
}

func checkRARArchiveSize(size int64) error {
	if size > maxRARArchiveBytes {
		return rarIssue("rar_limits", "RAR archive exceeds the 2 GiB file limit.")
	}
	return nil
}

func IsRARFormat(format string) bool {
	switch strings.ToLower(strings.TrimPrefix(format, ".")) {
	case "rar", "cbr":
		return true
	}
	return false
}

func collectRARPages(path string) ([]rarPage, error) {
	var pages []rarPage
	err := walkRAR(path, func(ordinal int, header *rardecode.FileHeader, reader io.Reader) (bool, error) {
		name, ok := rarRegularMember(header)
		if !ok || contentType(name) == "application/octet-stream" {
			return false, nil
		}
		if len(pages) == maxRARPages {
			return false, rarIssue("rar_limits", "RAR comic exceeds the 1,500-page limit.")
		}
		if header.UnPackedSize == 0 {
			return false, rarIssue("rar_invalid", "RAR comic contains an empty image page.")
		}
		pages = append(pages, rarPage{name: name, ordinal: ordinal, size: header.UnPackedSize})
		return false, nil
	})
	if err != nil {
		return nil, err
	}
	if len(pages) == 0 {
		return nil, rarIssue("rar_no_image_pages", "RAR archive has no supported outer image pages.")
	}
	sortRAROuterPages(pages)
	return pages, nil
}

func walkRAR(path string, visit func(int, *rardecode.FileHeader, io.Reader) (bool, error)) error {
	rarDecoders <- struct{}{}
	defer func() { <-rarDecoders }()

	before, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() {
		return rarIssue("rar_unsupported", "RAR comic source must be a regular file.")
	}
	if err := checkRARArchiveSize(before.Size()); err != nil {
		return err
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	current, err := file.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(before, current) || before.Size() != current.Size() || !before.ModTime().Equal(current.ModTime()) {
		return fmt.Errorf("RAR source changed while opening")
	}
	input := io.NewSectionReader(file, 0, current.Size())
	// NewReader has no filesystem resolver and cannot open another volume.
	reader, err := rardecode.NewReader(input, rardecode.MaxDictionarySize(maxRARDictionary))
	if err != nil {
		// Keep the health classification for unreadable all-zero or empty
		// sources while avoiding another pass for regular comics.
		if _, headerErr := readBookValidationHeader(io.NewSectionReader(file, 0, current.Size())); headerErr != nil {
			return headerErr
		}
		return rarError(err)
	}
	total := int64(0)
	for ordinal := 0; ; ordinal++ {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return rarError(err)
		}
		if header.Encrypted || header.HeaderEncrypted {
			return rarError(rardecode.ErrArchivedFileEncrypted)
		}
		if header.UnKnownSize || header.UnPackedSize < 0 || header.PackedSize < 0 {
			return rarIssue("rar_unsupported", "RAR entry size is unavailable.")
		}
		switch {
		case ordinal >= maxRAREntries:
			return rarIssue("rar_limits", "RAR archive exceeds the 4,096-member limit.")
		case header.UnPackedSize > maxRAREntryBytes:
			return rarIssue("rar_limits", fmt.Sprintf("RAR member %q exceeds the 32 MiB member limit.", header.Name))
		case header.UnPackedSize > maxRARUnpackedBytes-total:
			return rarIssue("rar_limits", "RAR archive exceeds the 3 GiB unpacked total limit.")
		}
		total += header.UnPackedSize
		stop, err := visit(ordinal, header, reader)
		if err != nil {
			return rarError(err)
		}
		if stop {
			return nil
		}
	}
}

func rarIssue(code, message string) *BookFileIssue {
	return &BookFileIssue{Code: code, Message: message}
}

func rarError(err error) error {
	var issue *BookFileIssue
	var pathError *os.PathError
	if errors.As(err, &issue) || errors.As(err, &pathError) {
		return err
	}
	switch {
	case errors.Is(err, rardecode.ErrArchiveEncrypted), errors.Is(err, rardecode.ErrArchivedFileEncrypted),
		errors.Is(err, rardecode.ErrBadPassword), errors.Is(err, rardecode.ErrUnknownEncryptMethod):
		return rarIssue("rar_encrypted", "Encrypted RAR/CBR archives cannot be read.")
	case errors.Is(err, rardecode.ErrMultiVolume), errors.Is(err, rardecode.ErrBadVolumeNumber):
		return rarIssue("rar_multivolume", "Split RAR/CBR archives cannot be read. A single-volume archive is required.")
	case errors.Is(err, rardecode.ErrDictionaryTooLarge):
		return rarIssue("rar_limits", "RAR dictionary exceeds the 32 MiB decoding limit.")
	case errors.Is(err, rardecode.ErrUnknownVersion), errors.Is(err, rardecode.ErrPlatformIntSize),
		errors.Is(err, rardecode.ErrUnknownDecoder), errors.Is(err, rardecode.ErrUnsupportedDecoder),
		errors.Is(err, rardecode.ErrUnknownFilter):
		return rarIssue("rar_unsupported", "RAR version or compression method is unsupported.")
	default:
		return rarIssue("rar_invalid", "Cannot read RAR/CBR archive: "+err.Error())
	}
}

func rarImageConfig(reader io.Reader, name string) (rarImageMetadata, error) {
	config, err := imagecodec.Inspect(io.LimitReader(reader, maxRARHeaderBytes))
	if errors.Is(err, imagecodec.ErrJPEGCompatibilityDimensions) {
		return rarImageMetadata{}, rarIssue("rar_limits", "RAR comic JPEG with differing chroma sampling exceeds the compatibility pixel or dimension limit.")
	}
	if err != nil {
		return rarImageMetadata{}, rarIssue("rar_invalid", "RAR comic page is not a readable JPEG, PNG, WebP, or GIF image.")
	}
	switch config.Format {
	case "jpeg", "png", "webp", "gif":
	default:
		return rarImageMetadata{}, rarIssue("rar_unsupported", "RAR comic image format is unsupported.")
	}
	if config.Width <= 0 || config.Height <= 0 || config.Width > maxRARPageEdge ||
		config.Height > maxRARPageEdge || config.Width > maxRARPagePixels/config.Height {
		return rarImageMetadata{}, rarIssue("rar_limits", "RAR comic image exceeds the pixel or dimension limit.")
	}
	actual := "image/" + config.Format
	if actual != contentType(name) && config.Width > maxRARMislabeledPixels/config.Height {
		return rarImageMetadata{}, rarIssue("rar_limits", "RAR comic image with a mismatched extension exceeds the 36 megapixel verification limit.")
	}
	return rarImageMetadata{config: config, mediaType: actual}, nil
}

func verifyRARImageDecode(reader io.Reader, name string, metadata rarImageMetadata) error {
	if metadata.mediaType == contentType(name) && !metadata.config.UsesJPEGCompatibility {
		return nil
	}
	rarMislabeledDecodes <- struct{}{}
	defer func() { <-rarMislabeledDecodes }()

	decoded, format, err := metadata.config.Decode(reader)
	if err != nil || "image/"+format != metadata.mediaType {
		if metadata.config.UsesJPEGCompatibility {
			return rarIssue("rar_invalid", "RAR comic JPEG with differing chroma sampling could not be fully decoded.")
		}
		return rarIssue("rar_invalid", "RAR comic page with a mismatched extension could not be fully decoded.")
	}
	if size := decoded.Bounds().Size(); size.X != metadata.config.Width || size.Y != metadata.config.Height {
		return rarIssue("rar_invalid", "RAR comic image dimensions changed during decoding.")
	}
	return nil
}

func openRARPage(path string, index int) (io.ReadCloser, string, error) {
	if index < 0 {
		return nil, "", fmt.Errorf("page index %d out of range", index)
	}
	pages, err := collectRARPages(path)
	if err != nil && !isRARNoOuterPages(err) {
		return nil, "", err
	}
	if index < len(pages) {
		return openRARImage(path, pages[index])
	}
	layout, err := InspectRARComic(path)
	if err != nil {
		return nil, "", err
	}
	if index >= len(layout.Pages) {
		return nil, "", fmt.Errorf("page index %d out of range", index)
	}
	return OpenRARIndexedPage(path, layout.Pages[index])
}

func openRARCover(path string) (io.ReadCloser, string, error) {
	body, mediaType, err := openRAROuterCover(path)
	if !isRARNoOuterPages(err) {
		return body, mediaType, err
	}
	layout, err := InspectRARComic(path)
	if err != nil {
		return nil, "", err
	}
	return OpenRARIndexedCover(path, layout.Pages[0])
}

func openRAROuterCover(path string) (io.ReadCloser, string, error) {
	page, _, err := rarCover(path)
	if err != nil {
		return nil, "", err
	}
	return openRARImage(path, page)
}

func rarCover(path string) (rarPage, CoverMetadata, error) {
	pages, err := collectRARPages(path)
	if err != nil {
		return rarPage{}, CoverMetadata{}, err
	}
	configs := make(map[int]rarImageMetadata)
	targets := make(map[int]rarPage)
	for _, page := range pages[:min(len(pages), 8)] {
		targets[page.ordinal] = page
	}
	err = walkRAR(path, func(ordinal int, header *rardecode.FileHeader, reader io.Reader) (bool, error) {
		page, wanted := targets[ordinal]
		if !wanted {
			return false, nil
		}
		if err := checkRARImageHeader(header, page); err != nil {
			return false, err
		}
		config, err := rarImageConfig(reader, page.name)
		if err != nil {
			return false, err
		}
		configs[ordinal] = config
		delete(targets, ordinal)
		return len(targets) == 0, nil
	})
	if err != nil {
		return rarPage{}, CoverMetadata{}, err
	}
	if len(targets) > 0 {
		return rarPage{}, CoverMetadata{}, rarIssue("rar_invalid", "RAR image entries changed while reading.")
	}
	index := selectCoverIndex(len(pages), func(index int) string { return pages[index].name }, func(index int) (image.Config, bool) {
		metadata, ok := configs[pages[index].ordinal]
		return metadata.config.Config, ok
	})
	page := pages[index]
	metadata := configs[page.ordinal]
	cover := CoverMetadata{Name: page.name, FirstName: pages[0].name, ContentType: metadata.mediaType}
	if cover.ContentType == "image/jpeg" {
		cover.JPEGWidth, cover.JPEGHeight = metadata.config.Width, metadata.config.Height
	}
	return page, cover, nil
}

func checkRARImageHeader(header *rardecode.FileHeader, page rarPage) error {
	if header.IsDir || !header.Mode().IsRegular() || header.LinkType != rardecode.LinkTypeNone ||
		strings.ReplaceAll(header.Name, "\\", "/") != page.name || header.UnPackedSize != page.size {
		return rarIssue("rar_invalid", "RAR image entry changed while reading.")
	}
	return nil
}

func openRARImage(path string, page rarPage) (io.ReadCloser, string, error) {
	rarBodies <- struct{}{}
	data, mediaType, err := readRARImage(path, page)
	if err != nil {
		<-rarBodies
		return nil, "", err
	}
	return &rarImageBody{Reader: bytes.NewReader(data)}, mediaType, nil
}

func readRARImage(path string, page rarPage) ([]byte, string, error) {
	var data []byte
	var mediaType string
	err := walkRAR(path, func(ordinal int, header *rardecode.FileHeader, reader io.Reader) (bool, error) {
		if ordinal != page.ordinal {
			return false, nil
		}
		if err := checkRARImageHeader(header, page); err != nil {
			return false, err
		}
		payload, metadata, err := readRARImageData(reader, page)
		if err != nil {
			return false, err
		}
		data, mediaType = payload, metadata.mediaType
		return true, nil
	})
	if err == nil && data == nil {
		err = rarIssue("rar_invalid", "RAR image entry is missing.")
	}
	return data, mediaType, err
}

func readRARImageData(reader io.Reader, page rarPage) ([]byte, rarImageMetadata, error) {
	// Buffer one known-size image so a corrupt checksum is reported before
	// we send a successful response to the reader.
	payload := make([]byte, page.size)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return nil, rarImageMetadata{}, err
	}
	var extra [1]byte
	if n, err := io.ReadFull(reader, extra[:]); n > 0 || !errors.Is(err, io.EOF) {
		if err == nil {
			err = rarIssue("rar_invalid", "RAR image length does not match the archive directory.")
		}
		return nil, rarImageMetadata{}, err
	}
	metadata, err := rarImageConfig(bytes.NewReader(payload), page.name)
	if err != nil {
		return nil, rarImageMetadata{}, err
	}
	if err := verifyRARImageDecode(bytes.NewReader(payload), page.name, metadata); err != nil {
		return nil, rarImageMetadata{}, err
	}
	return payload, metadata, nil
}

type rarImageBody struct {
	*bytes.Reader
}

func (body *rarImageBody) Close() error {
	if body.Reader != nil {
		body.Reader = nil
		<-rarBodies
	}
	return nil
}

func hasRARExtension(path string) bool {
	return IsRARFormat(filepath.Ext(path))
}
