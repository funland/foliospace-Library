package scanner

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"foliospace-reader/internal/domain"
	"foliospace-reader/internal/launchcatalog"
)

const switchPlatformLabel = "Nintendo Switch"

// IsSwitchCatalogScanTarget identifies a scan limited to Switch content,
// which has no launch analysis or content hash retry work to schedule.
func IsSwitchCatalogScanTarget(library domain.Library, target string) bool {
	if library.AssetType != "game" || !filepath.IsAbs(target) {
		return false
	}
	target = filepath.Clean(target)
	relPath, err := filepath.Rel(library.RootPath, target)
	if err != nil || relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
		return false
	}
	info, err := os.Lstat(target)
	if err != nil {
		return false
	}
	if info.IsDir() {
		return hasSwitchPathContext(library, relPath)
	}
	return info.Mode().IsRegular() && launchcatalog.IsSwitchPackageFormat(filepath.Ext(target))
}

func hasSwitchPathContext(library domain.Library, directory string) bool {
	for _, value := range []string{library.RootPath, library.Name, directory} {
		for _, folder := range strings.Split(filepath.ToSlash(value), "/") {
			switch strings.ToLower(strings.TrimSpace(folder)) {
			case "switch", "nintendo switch", "nintendo-switch", "nintendoswitch":
				return true
			}
		}
	}
	return false
}

func (s *Scanner) indexSwitchGame(library domain.Library, path, relPath, ext string, info fs.FileInfo) error {
	if !info.Mode().IsRegular() {
		return fmt.Errorf("Nintendo Switch source must be a regular file")
	}
	source, err := os.Open(path)
	if err != nil {
		return err
	}
	defer source.Close()
	current, err := source.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(current, info) || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		return fmt.Errorf("Nintendo Switch source changed during scan")
	}
	if !hasSwitchFileStructure(source, uint64(info.Size()), ext) {
		return fmt.Errorf("invalid or incomplete Nintendo Switch %s file", ext)
	}

	name := filepath.Base(path)
	title := strings.TrimSuffix(name, filepath.Ext(name))
	pegasus, hasPegasus := pegasusEntryForGame(library.RootPath, path)
	if hasPegasus && strings.TrimSpace(pegasus.Name) != "" {
		title = strings.TrimSpace(pegasus.Name)
	}
	game, err := s.store.UpsertGame(domain.GameAsset{
		LibraryID: library.ID, Title: title, Platform: "switch", ROMSetName: switchPlatformLabel,
		Format: strings.TrimPrefix(ext, "."), FilePath: path, RelPath: filepath.ToSlash(relPath),
		Size: info.Size(), MTime: info.ModTime(), Compatibility: "unsupported", CatalogRole: launchcatalog.RoleNeedsCuration,
	})
	if err != nil {
		return err
	}
	if err := s.store.ReplaceGameFiles(game.ID, []domain.GameFile{{
		Name: name, FilePath: path, Size: info.Size(), MTime: info.ModTime(), Role: "package", Position: 0,
	}}); err != nil {
		return err
	}
	if err := s.applyPegasusMetadata(game.ID, pegasus, hasPegasus); err != nil {
		return err
	}
	return s.applyGamelistMetadata(library, path, filepath.ToSlash(relPath), game.ID)
}

func (s *Scanner) canSkipSwitchGame(library domain.Library, path, ext string, info fs.FileInfo) bool {
	game, err := s.store.GameByPath(path)
	if err != nil || !info.Mode().IsRegular() || game.LibraryID != library.ID ||
		game.CatalogRole != launchcatalog.RoleNeedsCuration || game.Compatibility != "unsupported" ||
		game.Format != strings.TrimPrefix(ext, ".") || game.Size != info.Size() || !game.MTime.Equal(info.ModTime()) {
		return false
	}
	files, err := s.store.GameFiles(game.ID)
	return err == nil && len(files) == 1 && files[0].Role == "package" && files[0].Position == 0 &&
		files[0].Name == filepath.Base(path) && files[0].FilePath == path &&
		files[0].Size == info.Size() && files[0].MTime.Equal(info.ModTime())
}

// The unencrypted container layout can identify a plausible, complete file.
// It cannot identify a title, distinguish base/patch/DLC, or establish launch support.
func hasSwitchFileStructure(source io.ReaderAt, size uint64, ext string) bool {
	var header [0x40]byte
	switch ext {
	case ".nsp":
		return hasSwitchPartition(source, size, 0, 0, "PFS0", 0x18)
	case ".xci":
		if _, err := source.ReadAt(header[:], 0x100); err != nil || string(header[:4]) != "HEAD" {
			return false
		}
		offset := binary.LittleEndian.Uint64(header[0x30:0x38])
		headerSize := binary.LittleEndian.Uint64(header[0x38:0x40])
		return offset >= 0x140 && headerSize > 0 &&
			hasSwitchPartition(source, size, offset, headerSize, "HFS0", 0x40)
	case ".nro":
		return hasSwitchNRO(source, size)
	default:
		return false
	}
}

func hasSwitchNRO(source io.ReaderAt, size uint64) bool {
	var header [0x80]byte
	if _, err := source.ReadAt(header[:], 0); err != nil || string(header[0x10:0x14]) != "NRO0" {
		return false
	}
	imageSize := uint64(binary.LittleEndian.Uint32(header[0x18:0x1c]))
	if imageSize < uint64(len(header)) || imageSize > size {
		return false
	}
	// The text segment includes the NRO header. rodata and data follow it.
	if binary.LittleEndian.Uint32(header[0x20:0x24]) != 0 ||
		binary.LittleEndian.Uint32(header[0x24:0x28]) < uint32(len(header)) {
		return false
	}
	var previousEnd uint64
	for field := 0x20; field < 0x38; field += 8 {
		offset := uint64(binary.LittleEndian.Uint32(header[field : field+4]))
		length := uint64(binary.LittleEndian.Uint32(header[field+4 : field+8]))
		if offset < previousEnd || offset > imageSize || length > imageSize-offset {
			return false
		}
		previousEnd = offset + length
	}
	if imageSize == size {
		return true
	}

	// Optional icon, NACP and RomFS locations are relative to the ASET header.
	var assets [0x38]byte
	assetSize := size - imageSize
	if assetSize < uint64(len(assets)) {
		return false
	}
	if _, err := source.ReadAt(assets[:], int64(imageSize)); err != nil || string(assets[:4]) != "ASET" {
		return false
	}
	for field := 8; field < len(assets); field += 16 {
		offset := binary.LittleEndian.Uint64(assets[field : field+8])
		length := binary.LittleEndian.Uint64(assets[field+8 : field+16])
		if length > 0 && (offset < uint64(len(assets)) || offset > assetSize || length > assetSize-offset) {
			return false
		}
	}
	return true
}

func hasSwitchPartition(source io.ReaderAt, size, start, declaredHeaderSize uint64, magic string, entrySize uint64) bool {
	const maxPartitionHeader = 1 << 20
	var header [16]byte
	if start > size || size-start < uint64(len(header)) {
		return false
	}
	if _, err := source.ReadAt(header[:], int64(start)); err != nil || string(header[:4]) != magic {
		return false
	}
	count := uint64(binary.LittleEndian.Uint32(header[4:8]))
	nameSize := uint64(binary.LittleEndian.Uint32(header[8:12]))
	entriesSize := count * entrySize
	tableSize := entriesSize + nameSize
	headerSize := uint64(len(header)) + tableSize
	if count == 0 || nameSize == 0 || headerSize > maxPartitionHeader || headerSize > size-start ||
		(declaredHeaderSize != 0 && declaredHeaderSize != headerSize) {
		return false
	}
	table := make([]byte, tableSize)
	if _, err := source.ReadAt(table, int64(start)+int64(len(header))); err != nil {
		return false
	}
	names := table[entriesSize:]
	lastTerminator := bytes.LastIndexByte(names, 0)
	if lastTerminator < 0 {
		return false
	}
	dataSize := size - start - headerSize
	hasData := false
	for offset := uint64(0); offset < entriesSize; offset += entrySize {
		entry := table[offset : offset+entrySize]
		fileOffset := binary.LittleEndian.Uint64(entry[:8])
		fileSize := binary.LittleEndian.Uint64(entry[8:16])
		nameOffset := uint64(binary.LittleEndian.Uint32(entry[16:20]))
		if nameOffset >= uint64(lastTerminator) || names[nameOffset] == 0 || fileOffset > dataSize || fileSize > dataSize-fileOffset {
			return false
		}
		hasData = hasData || fileSize > 0
	}
	return hasData
}
