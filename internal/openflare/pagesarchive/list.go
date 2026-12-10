// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package pagesarchive

import (
	"archive/tar"
	"archive/zip"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/bodgit/sevenzip"
	"github.com/ulikunitz/xz"
)

type archiveFile interface {
	Name() string
	Mode() os.FileMode
	IsDir() bool
	Size() uint64
	Open() (io.ReadCloser, error)
}

type zipArchiveFile struct {
	file *zip.File
}

func (z zipArchiveFile) Name() string      { return z.file.Name }
func (z zipArchiveFile) Mode() os.FileMode { return z.file.Mode() }
func (z zipArchiveFile) IsDir() bool       { return z.file.FileInfo().IsDir() }
func (z zipArchiveFile) Size() uint64      { return z.file.UncompressedSize64 }
func (z zipArchiveFile) Open() (io.ReadCloser, error) {
	return z.file.Open()
}

type sevenZipArchiveFile struct {
	file *sevenzip.File
}

func (z sevenZipArchiveFile) Name() string      { return z.file.Name }
func (z sevenZipArchiveFile) Mode() os.FileMode { return z.file.Mode() }
func (z sevenZipArchiveFile) IsDir() bool       { return z.file.FileInfo().IsDir() }
func (z sevenZipArchiveFile) Size() uint64      { return z.file.UncompressedSize }
func (z sevenZipArchiveFile) Open() (io.ReadCloser, error) {
	return z.file.Open()
}

// listRandomAccessEntriesAt lists zip/7z members without reading their bodies.
// Tar-family archives use the sequential streaming paths in inspect.go/extract.go.
func listRandomAccessEntriesAt(ra io.ReaderAt, size int64, format Format) ([]Entry, error) {
	if size < 0 {
		return nil, errors.New("invalid pages package size")
	}
	switch format {
	case FormatZip:
		return listZipEntriesAt(ra, size)
	case FormatSevenZip:
		return listSevenZipEntriesAt(ra, size)
	case FormatTar, FormatTarGz, FormatTarXz, FormatTarBz2:
		return nil, fmt.Errorf("unsupported random-access pages package format: %s", format)
	default:
		return nil, fmt.Errorf("unsupported random-access pages package format: %s", format)
	}
}

func entriesFromArchiveFiles(files []archiveFile) []Entry {
	entries := make([]Entry, 0, len(files))
	for _, item := range files {
		file := item
		mode := file.Mode()
		isDir := file.IsDir()
		isSymlink := mode&os.ModeSymlink != 0
		isSpecial := !isDir && !isSymlink && !mode.IsRegular()
		entries = append(entries, Entry{
			Name:      file.Name(),
			IsDir:     isDir,
			IsSymlink: isSymlink,
			IsSpecial: isSpecial,
			Size:      file.Size(),
			Open:      file.Open,
		})
	}
	return entries
}

func listZipEntriesAt(ra io.ReaderAt, size int64) ([]Entry, error) {
	reader, err := zip.NewReader(ra, size)
	if err != nil {
		return nil, fmt.Errorf("open zip pages package: %w", err)
	}
	files := make([]archiveFile, 0, len(reader.File))
	for _, item := range reader.File {
		files = append(files, zipArchiveFile{file: item})
	}
	return entriesFromArchiveFiles(files), nil
}

func listSevenZipEntriesAt(ra io.ReaderAt, size int64) ([]Entry, error) {
	reader, err := sevenzip.NewReader(ra, size)
	if err != nil {
		return nil, fmt.Errorf("open 7z pages package: %w", err)
	}
	files := make([]archiveFile, 0, len(reader.File))
	for _, item := range reader.File {
		files = append(files, sevenZipArchiveFile{file: item})
	}
	return entriesFromArchiveFiles(files), nil
}

var errDecodedTarBudget = errors.New("pages decoded TAR size exceeds limit")

// decodedTarReader keeps budget exhaustion distinct from a valid TAR EOF.
// Exposing only Read also prevents TAR from seeking past uncounted bytes.
type decodedTarReader struct {
	io.LimitedReader
}

func (r *decodedTarReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.N == 0 {
		return 0, errDecodedTarBudget
	}
	return r.LimitedReader.Read(p)
}

func openTarFamilyReader(r io.Reader, format Format, maxDecodedBytes int64) (*tar.Reader, func() error, error) {
	decoded := r
	closeReader := func() error { return nil }
	switch format {
	case FormatTar:
	case FormatTarGz:
		gzReader, err := gzip.NewReader(r)
		if err != nil {
			return nil, nil, fmt.Errorf("open gzip pages package: %w", err)
		}
		decoded, closeReader = gzReader, gzReader.Close
	case FormatTarXz:
		xzReader, err := xz.NewReader(r)
		if err != nil {
			return nil, nil, fmt.Errorf("open xz pages package: %w", err)
		}
		decoded = xzReader
	case FormatTarBz2:
		decoded = bzip2.NewReader(r)
	case FormatZip, FormatSevenZip:
		return nil, nil, fmt.Errorf("unsupported tar family format: %s", format)
	default:
		return nil, nil, fmt.Errorf("unsupported tar family format: %s", format)
	}
	if maxDecodedBytes > 0 {
		decoded = &decodedTarReader{io.LimitedReader{R: decoded, N: maxDecodedBytes}}
	}
	return tar.NewReader(decoded), closeReader, nil
}

func entryFromTarHeader(header *tar.Header) Entry {
	entry := Entry{Name: header.Name}
	if header.Size > 0 {
		entry.Size = uint64(header.Size) //nolint:gosec // archive/tar rejects negative sizes
	}
	switch header.Typeflag {
	case tar.TypeReg, tar.TypeRegA: //nolint:staticcheck // TypeRegA appears in older archives
		// Regular file.
	case tar.TypeDir:
		entry.IsDir = true
	case tar.TypeSymlink:
		entry.IsSymlink = true
	case tar.TypeLink:
		entry.IsHardlink = true
	default:
		entry.IsSpecial = true
	}
	return entry
}
