package archive

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/nwaples/rardecode/v2"
)

const (
	rarZIPPagePrefix           = "rarzip://"
	maxRARZIPNameBytes         = 4096
	maxRARZIPChapterPages      = 512
	maxRARZIPChapterMembers    = 1024
	maxRARZIPChapterTotal      = 512 << 20
	maxRARZIPDirectoryBytes    = 2 << 20
	maxRARZIPAllChapterMembers = 16384
	maxRARZIPLocatorBytes      = 2*maxRARZIPNameBytes*2 + 256
)

type rarZIPPage struct {
	chapter rarPage
	member  rarPage
	digest  [sha256.Size]byte
}

type rarZIPBudget struct {
	members    int
	pages      int
	unpacked   uint64
	compressed uint64
}

func inspectRARChapter(reader io.Reader, chapter rarPage, budget *rarZIPBudget) (rarChapter, error) {
	result := rarChapter{name: chapter.name}
	if !validRARZIPName(chapter.name) {
		result.warning = "Invalid or overlong chapter name."
		return result, nil
	}
	if chapter.size == 0 {
		result.warning = "ZIP chapter is empty."
		return result, nil
	}
	if err := withRARChapterFile(reader, chapter.size, func(file *os.File) error {
		files, err := readRARZIPDirectory(file, chapter.size)
		if err != nil {
			return err
		}
		pages, warning, err := collectRARZIPPages(chapter, files, budget)
		if err != nil {
			return err
		}
		sort.SliceStable(pages, func(i, j int) bool {
			return compareComicNames(pages[i].member.name, pages[j].member.name) < 0
		})
		result.pages = pages
		result.warning = warning
		return nil
	}); err != nil {
		var issue *BookFileIssue
		if errors.As(err, &issue) && issue.Code == "rar_nested_chapter" {
			result.warning = issue.Message
			return result, nil
		}
		err = rarError(err)
		if errors.As(err, &issue) {
			return result, rarIssue(issue.Code, fmt.Sprintf("ZIP chapter %q: %s", chapter.name, issue.Message))
		}
		return result, fmt.Errorf("ZIP chapter %q: %w", chapter.name, err)
	}
	return result, nil
}

func collectRARZIPPages(chapter rarPage, files []*zip.File, budget *rarZIPBudget) ([]rarZIPPage, string, error) {
	if len(files) > maxRARZIPAllChapterMembers-budget.members {
		return nil, "", rarZIPIssue("RAR comic exceeds the combined ZIP chapter member limit.")
	}
	budget.members += len(files)
	var unpacked, compressed uint64
	var members []rarZIPPage
	for ordinal, file := range files {
		if file.CompressedSize64 > maxRAREntryBytes || file.UncompressedSize64 > maxRAREntryBytes {
			return nil, "", rarZIPIssue(fmt.Sprintf("ZIP member %q exceeds the 32 MiB member limit.", file.Name))
		}
		unpacked += file.UncompressedSize64
		compressed += file.CompressedSize64
		name := strings.ReplaceAll(file.Name, "\\", "/")
		if !file.Mode().IsRegular() || isMacOSResourceForkEntry(name) || contentType(name) == "application/octet-stream" {
			continue
		}
		if !validRARZIPName(name) {
			return nil, "", rarZIPIssue(fmt.Sprintf("Unsafe or overlong ZIP image path %q.", file.Name))
		}
		if file.Flags&1 != 0 {
			return nil, "", rarZIPIssue(fmt.Sprintf("Encrypted ZIP image %q cannot be read.", file.Name))
		}
		if file.Method != zip.Store && file.Method != zip.Deflate {
			return nil, "", rarZIPIssue(fmt.Sprintf("ZIP image %q uses an unsupported compression method.", file.Name))
		}
		members = append(members, rarZIPPage{chapter: chapter, member: rarPage{name: name, ordinal: ordinal, size: int64(file.UncompressedSize64)}})
	}
	if len(members) == 0 {
		return nil, "", rarZIPIssue("ZIP chapter has no supported image pages.")
	}
	if len(members) > maxRARZIPChapterPages || unpacked > maxRARZIPChapterTotal || compressed > maxRARZIPChapterTotal {
		return nil, "", rarZIPIssue("ZIP chapter exceeds the 512-page or 512 MiB declared member data limit.")
	}
	switch {
	case len(members) > maxRARInnerPages-budget.pages:
		return nil, "", rarZIPIssue(fmt.Sprintf("RAR comic exceeds the combined %d-page ZIP chapter limit.", maxRARInnerPages))
	case compressed > maxRARInnerZIPBytes-budget.compressed:
		return nil, "", rarZIPIssue(fmt.Sprintf("RAR comic exceeds the combined %d GiB declared compressed ZIP chapter data limit.", maxRARInnerZIPBytes>>30))
	case unpacked > maxRARInnerZIPBytes-budget.unpacked:
		return nil, "", rarZIPIssue(fmt.Sprintf("RAR comic exceeds the combined %d GiB declared unpacked ZIP chapter data limit.", maxRARInnerZIPBytes>>30))
	}
	// Count declared work before opening members. Failed chapters still
	// consume the shared budget because successful reads may precede an error.
	budget.pages += len(members)
	budget.unpacked += unpacked
	budget.compressed += compressed
	pages := members[:0]
	var firstFailure string
	var failed int
	for _, page := range members {
		err := verifyRARZIPImage(files[page.member.ordinal], &page)
		if err != nil {
			var pathError *os.PathError
			if errors.As(err, &pathError) {
				return nil, "", err
			}
			failed++
			if firstFailure == "" {
				firstFailure = fmt.Sprintf("Cannot read ZIP image %q: %s", page.member.name, rarZIPImageReason(err))
			}
			continue
		}
		pages = append(pages, page)
	}
	if failed > 0 {
		return pages, fmt.Sprintf("ZIP chapter skipped %d image page(s). %s", failed, firstFailure), nil
	}
	return pages, "", nil
}

func verifyRARZIPImage(file *zip.File, page *rarZIPPage) error {
	if page.member.size == 0 {
		return rarZIPIssue("ZIP image is empty.")
	}
	body, err := file.Open()
	if err != nil {
		return err
	}
	defer body.Close()
	crc := crc32.NewIEEE()
	input := &rarZIPImageReader{Reader: io.TeeReader(body, crc)}
	digest := sha256.New()
	imageErr := verifyRARImage(input, page.member, digest)
	// Header and image decoders can hide ZIP read errors or stop early.
	// Finish the bounded member stream before reporting an image error.
	if imageErr != nil && input.err == nil {
		_, _ = io.Copy(io.Discard, input)
	}
	if input.err != nil {
		return input.err
	}
	// archive/zip skips the CRC comparison for some zero-valued entries.
	if crc.Sum32() != file.CRC32 {
		return zip.ErrChecksum
	}
	if imageErr != nil {
		return imageErr
	}
	copy(page.digest[:], digest.Sum(nil))
	return nil
}

type rarZIPImageReader struct {
	io.Reader
	err error
}

func (reader *rarZIPImageReader) Read(p []byte) (int, error) {
	n, err := reader.Reader.Read(p)
	if err != nil && err != io.EOF && reader.err == nil {
		reader.err = err
	}
	return n, err
}

func rarZIPImageReason(err error) string {
	var deflateError flate.CorruptInputError
	switch {
	case errors.Is(err, zip.ErrChecksum):
		return "ZIP member checksum mismatch (CRC32)."
	case errors.Is(err, zip.ErrFormat):
		return "ZIP member header or declared size is invalid."
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "ZIP member is truncated (unexpected EOF)."
	case errors.As(err, &deflateError):
		return fmt.Sprintf("ZIP member Deflate data is corrupt: %s", err)
	default:
		return err.Error()
	}
}

func withRARChapterFile(reader io.Reader, size int64, visit func(*os.File) error) error {
	file, err := os.CreateTemp("", "foliospace-rar-chapter-*")
	if err != nil {
		return err
	}
	// Unlink the open scratch file where supported so process interruption
	// cannot leave chapter bytes in the temporary directory.
	removeAfterClose := os.Remove(file.Name()) != nil
	defer func() {
		_ = file.Close()
		if removeAfterClose {
			_ = os.Remove(file.Name())
		}
	}()
	// A ZIP reader needs random access to its directory. Keep only one
	// bounded RAR member on disk per decoder, without writing named entries.
	bounded := &io.LimitedReader{R: reader, N: size + 1}
	written, err := io.Copy(file, bounded)
	if err != nil {
		return err
	}
	if written != size {
		return rarIssue("rar_invalid", "RAR chapter length does not match the archive directory.")
	}
	return visit(file)
}

func rarZIPIssue(message string) *BookFileIssue {
	return rarIssue("rar_nested_chapter", message)
}

func validRARZIPName(name string) bool {
	return len(name) <= maxRARZIPNameBytes && !strings.ContainsRune(name, 0) &&
		fs.ValidPath(strings.ToValidUTF8(name, "\uFFFD")) && name != "."
}

// The locator encodes both member ordinals, lengths, raw names, and the image
// digest. A repeated member name cannot redirect the indexed read to its peer.
func (page rarZIPPage) locator() string {
	encode := base64.RawURLEncoding.EncodeToString
	return fmt.Sprintf("%s%d/%d/%d/%d/%s/%s/%x", rarZIPPagePrefix,
		page.chapter.ordinal, page.member.ordinal, page.chapter.size, page.member.size,
		encode([]byte(page.chapter.name)), encode([]byte(page.member.name)), page.digest)
}

func parseRARZIPPage(locator string) (rarZIPPage, error) {
	invalid := rarIssue("rar_invalid", "RAR ZIP chapter page reference is invalid.")
	if len(locator) > maxRARZIPLocatorBytes {
		return rarZIPPage{}, invalid
	}
	fields := strings.Split(strings.TrimPrefix(locator, rarZIPPagePrefix), "/")
	if len(fields) != 7 {
		return rarZIPPage{}, invalid
	}
	chapterOrdinal, chapterOrdinalErr := strconv.Atoi(fields[0])
	memberOrdinal, memberOrdinalErr := strconv.Atoi(fields[1])
	chapterSize, chapterSizeErr := strconv.ParseInt(fields[2], 10, 64)
	memberSize, memberSizeErr := strconv.ParseInt(fields[3], 10, 64)
	chapterName, chapterNameErr := base64.RawURLEncoding.DecodeString(fields[4])
	memberName, memberNameErr := base64.RawURLEncoding.DecodeString(fields[5])
	digest, digestErr := hex.DecodeString(fields[6])
	if chapterOrdinalErr != nil || memberOrdinalErr != nil || chapterSizeErr != nil || memberSizeErr != nil ||
		chapterNameErr != nil || memberNameErr != nil || digestErr != nil || len(digest) != sha256.Size ||
		chapterOrdinal < 0 || chapterOrdinal >= maxRAREntries || memberOrdinal < 0 || memberOrdinal >= maxRARZIPChapterMembers ||
		chapterSize <= 0 || chapterSize > maxRAREntryBytes || memberSize <= 0 || memberSize > maxRAREntryBytes ||
		!validRARZIPName(string(chapterName)) || !validRARZIPName(string(memberName)) {
		return rarZIPPage{}, invalid
	}
	return rarZIPPage{
		chapter: rarPage{name: string(chapterName), size: chapterSize, ordinal: chapterOrdinal},
		member:  rarPage{name: string(memberName), size: memberSize, ordinal: memberOrdinal},
		digest:  [sha256.Size]byte(digest),
	}, nil
}

func openRARZIPPage(filename string, page rarZIPPage) (io.ReadCloser, string, error) {
	rarBodies <- struct{}{}
	data, metadata, err := readRARZIPPage(filename, page)
	if err != nil {
		<-rarBodies
		return nil, "", err
	}
	return &rarImageBody{Reader: bytes.NewReader(data)}, metadata.mediaType, nil
}

func readRARZIPPage(filename string, page rarZIPPage) ([]byte, rarImageMetadata, error) {
	var data []byte
	var metadata rarImageMetadata
	err := walkRAR(filename, func(ordinal int, header *rardecode.FileHeader, reader io.Reader) (bool, error) {
		if ordinal != page.chapter.ordinal {
			return false, nil
		}
		if err := checkRARImageHeader(header, page.chapter); err != nil {
			return false, err
		}
		err := withRARChapterFile(reader, page.chapter.size, func(file *os.File) error {
			files, err := readRARZIPDirectory(file, page.chapter.size)
			if err != nil {
				return err
			}
			if page.member.ordinal >= len(files) {
				return rarZIPIssue("Indexed ZIP chapter image is missing.")
			}
			member := files[page.member.ordinal]
			if !member.Mode().IsRegular() || member.Flags&1 != 0 ||
				strings.ReplaceAll(member.Name, "\\", "/") != page.member.name ||
				member.UncompressedSize64 != uint64(page.member.size) || member.CompressedSize64 > maxRAREntryBytes {
				return rarZIPIssue("Indexed ZIP chapter image changed while reading.")
			}
			body, err := member.Open()
			if err != nil {
				return err
			}
			defer body.Close()
			data, metadata, err = readRARImageData(body, page.member)
			if err == nil && crc32.ChecksumIEEE(data) != member.CRC32 {
				return zip.ErrChecksum
			}
			if err == nil && sha256.Sum256(data) != page.digest {
				return rarZIPIssue("Indexed ZIP chapter image content changed. Reindex this comic before reading.")
			}
			return err
		})
		return true, err
	})
	if err == nil && data == nil {
		err = rarZIPIssue("Indexed ZIP chapter is missing.")
	}
	if err != nil {
		return nil, rarImageMetadata{}, fmt.Errorf("%q: %w", page.chapter.name, err)
	}
	return data, metadata, nil
}

// archive/zip reads headers until it finds the end and can allocate based on
// their true count rather than the EOCD's advertised count. Verify this
// classic, single-disk directory (size, count and each record boundary)
// before asking Go to allocate filenames and metadata from it.
func readRARZIPDirectory(file io.ReaderAt, size int64) ([]*zip.File, error) {
	const eocdBytes = 22
	const centralFixedBytes = 46
	if size < eocdBytes {
		return nil, rarZIPIssue("ZIP chapter has no complete end-of-directory record.")
	}
	tail := make([]byte, min(size, eocdBytes+65535))
	if _, err := file.ReadAt(tail, size-int64(len(tail))); err != nil {
		return nil, err
	}
	mark := bytes.LastIndex(tail[:len(tail)-eocdBytes+4], []byte("PK\x05\x06"))
	if mark < 0 {
		return nil, rarZIPIssue("ZIP chapter has no end-of-directory record.")
	}
	u16 := binary.LittleEndian.Uint16
	u32 := binary.LittleEndian.Uint32
	end := tail[mark:]
	count := u16(end[10:])
	directorySize := int64(u32(end[12:]))
	offset := int64(u32(end[16:]))
	if u16(end[4:]) != 0 || u16(end[6:]) != 0 || u16(end[8:]) != count || count == 65535 ||
		directorySize == 0xffffffff || offset == 0xffffffff {
		return nil, rarZIPIssue("Split or ZIP64 chapter directories are unsupported.")
	}
	if int(u16(end[20:])) != len(end)-eocdBytes || offset+directorySize != size-int64(len(end)) {
		return nil, rarZIPIssue("ZIP chapter directory offsets or comment length are invalid.")
	}
	if count > maxRARZIPChapterMembers || directorySize > maxRARZIPDirectoryBytes {
		return nil, rarZIPIssue("ZIP chapter directory exceeds the 1,024-member or 2 MiB limit.")
	}
	remaining := directorySize
	var fixed [centralFixedBytes]byte
	for range int(count) {
		if remaining < centralFixedBytes {
			return nil, rarZIPIssue("ZIP chapter directory has fewer members than declared.")
		}
		if _, err := file.ReadAt(fixed[:], offset); err != nil {
			return nil, err
		}
		if !bytes.Equal(fixed[:4], []byte("PK\x01\x02")) || u16(fixed[34:]) != 0 {
			return nil, rarZIPIssue("ZIP chapter directory contains an invalid or split member.")
		}
		length := int64(centralFixedBytes) + int64(u16(fixed[28:])) + int64(u16(fixed[30:])) + int64(u16(fixed[32:]))
		offset += length
		remaining -= length
	}
	if remaining != 0 {
		return nil, rarZIPIssue("ZIP chapter directory length or member count does not match its records.")
	}
	reader, err := zip.NewReader(file, size)
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, rarZIPIssue("Cannot open ZIP chapter directory: " + err.Error())
	}
	if len(reader.File) != int(count) {
		return nil, rarZIPIssue("ZIP chapter directory member count changed while reading.")
	}
	return reader.File, nil
}
