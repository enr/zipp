package core

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// WriterRequest represents a request for a write operation.
type WriterRequest struct {
	FileToAdd string `yaml:"file"`
	// InnerPath is the path in the archive; a path in a nested archive follows the one of the archive and a "#".
	// If empty, or ending with "#", it is the path of the file.
	InnerPath   string `yaml:"inner"`
	ZipPath     string `yaml:"zip"`
	DryRun      bool   `yaml:"-"`
	Force       bool   `yaml:"-"`
	NoOverwrite bool   `yaml:"-"`
}

// ZipWriter writes content to a zip archive.
type ZipWriter struct {
	ui *UI
}

// NewZipWriter is the factory function for ZipWriter.
func NewZipWriter(ui *UI) *ZipWriter {
	return &ZipWriter{ui: ui}
}

// layer is an archive to update: the one on disk, or one nested in the previous layer.
type layer struct {
	name   string
	path   string
	reader *zip.ReadCloser
	// target is the path of the entry to add or replace, and replaced the existing one, if any.
	target   string
	replaced *zip.File
}

// source is a file to write in an archive.
type source struct {
	path     string
	mode     os.FileMode
	modified time.Time
}

// Write adds a file to an archive, copying the other entries as they are.
func (w *ZipWriter) Write(params WriterRequest) error {
	return w.WriteContext(context.Background(), params)
}

// WriteContext is like Write, and leaves the archive unchanged if the context is canceled.
func (w *ZipWriter) WriteContext(ctx context.Context, params WriterRequest) (err error) {
	zipPath, added, err := checkRequest(params)
	if err != nil {
		return err
	}
	tmpDir, err := os.MkdirTemp("", "zipw_")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	layers, err := openLayers(ctx, zipPath, tmpDir, params)
	defer func() {
		for _, l := range layers {
			l.reader.Close()
		}
	}()
	if err != nil {
		return err
	}
	last := layers[len(layers)-1]
	if last.replaced != nil && params.NoOverwrite {
		return entryExists(last.target)
	}
	if params.DryRun {
		dryRun(params, layers)
		return nil
	}
	if last.replaced != nil && !params.Force {
		if err := w.confirmOverwrite(last.target); err != nil {
			return err
		}
	}
	return w.update(ctx, zipPath, tmpDir, added, layers)
}

// checkRequest returns the path of the archive to replace and the file to add.
func checkRequest(params WriterRequest) (string, source, error) {
	if params.ZipPath == "" {
		return "", source{}, withHint("missing_arg", errors.New("missing the archive to update"))
	}
	if params.Force && params.NoOverwrite {
		return "", source{}, withHint("usage", errors.New("force and no-overwrite can not be used together"))
	}
	fi, err := os.Stat(params.FileToAdd)
	if err != nil {
		return "", source{}, withHint("file_not_found", fmt.Errorf("invalid path for the file to add: %q", params.FileToAdd))
	}
	if fi.IsDir() {
		return "", source{}, fmt.Errorf("the file to add is a directory: %q", params.FileToAdd)
	}
	// If the archive is a link, the file it leads to is updated and the link is preserved.
	zipPath, err := filepath.EvalSymlinks(params.ZipPath)
	if err != nil {
		return "", source{}, withHint("file_not_found", fmt.Errorf("archive not found: %q", params.ZipPath))
	}
	added := source{path: params.FileToAdd, mode: 0644, modified: fi.ModTime()}
	// What is not a regular file, such as the output of a command, has no meaningful permissions.
	if fi.Mode().IsRegular() {
		added.mode = fi.Mode().Perm()
	}
	return zipPath, added, nil
}

func entryExists(name string) error {
	return withHint("entry_exists", fmt.Errorf("entry %q already exists in archive", name))
}

func (w *ZipWriter) confirmOverwrite(name string) error {
	overwrite, err := w.ui.Confirm(fmt.Sprintf("Warning: %q already exists in the archive. Overwrite?", name), false)
	if err != nil {
		return err
	}
	if !overwrite {
		return withHint("entry_exists", fmt.Errorf("skipped: entry %q not overwritten", name))
	}
	return nil
}

// dryRun prints what would happen without touching any file.
func dryRun(params WriterRequest, layers []*layer) {
	last := layers[len(layers)-1]
	fmt.Fprintf(os.Stderr, "[dry-run] Would add:     %s\n", params.FileToAdd)
	fmt.Fprintf(os.Stderr, "[dry-run] Destination:   %s :: %s\n", params.ZipPath, last.target)
	if last.replaced != nil {
		fmt.Fprintf(os.Stderr, "[dry-run] The entry already exists and would be overwritten.\n")
	}
	if len(layers) > 1 {
		names := []string{}
		for _, l := range layers {
			names = append(names, l.name)
		}
		fmt.Fprintf(os.Stderr, "[dry-run] Nesting path:  %s\n", strings.Join(names, " → "))
	}
	fmt.Fprintf(os.Stderr, "[dry-run] No files written.\n")
}

// openLayers opens the archive and the nested ones leading to the entry to write.
// The layers already opened are returned also in case of error.
func openLayers(ctx context.Context, zipPath string, tmpDir string, params WriterRequest) ([]*layer, error) {
	tokens := strings.Split(params.InnerPath, "#")
	nested, inner := tokens[:len(tokens)-1], tokens[len(tokens)-1]

	layers := []*layer{}
	current, name := zipPath, params.ZipPath
	for i := 0; ; i++ {
		r, err := zip.OpenReader(current)
		if err != nil {
			return layers, withHint("invalid_zip", fmt.Errorf("error opening archive %s: %w", name, err))
		}
		l := &layer{name: name, path: current, reader: r}
		layers = append(layers, l)
		if i == len(nested) {
			l.target, err = targetPath(inner, params.FileToAdd, r.File)
			if err != nil {
				return layers, err
			}
			l.replaced = findEntry(r.File, l.target)
			return layers, nil
		}
		if l.target, err = cleanEntryPath(nested[i]); err != nil {
			return layers, err
		}
		if err := checkParents(r.File, l.target); err != nil {
			return layers, err
		}
		l.replaced = findEntry(r.File, l.target)
		if l.replaced == nil || !l.replaced.Mode().IsRegular() {
			return layers, withHint("nested_zip_not_found", fmt.Errorf("nested archive %q not found in %s", l.target, name))
		}
		current, name = filepath.Join(tmpDir, fmt.Sprintf("%d.in", i)), l.target
		if err := extractTo(ctx, l.replaced, current); err != nil {
			return layers, fmt.Errorf("error extracting %s: %w", name, err)
		}
	}
}

// targetPath returns the path in the archive of the file to add.
func targetPath(inner string, fileToAdd string, entries []*zip.File) (string, error) {
	base := filepath.Base(fileToAdd)
	if strings.TrimSpace(inner) == "" {
		// The path of the file, without what has no meaning in an archive: the root and the parent directories.
		p := filepath.ToSlash(filepath.Clean(fileToAdd))
		p = strings.TrimLeft(p[len(filepath.VolumeName(fileToAdd)):], "/")
		for strings.HasPrefix(p, "../") {
			p = strings.TrimPrefix(p, "../")
		}
		inner = p
	}
	target, err := cleanEntryPath(inner)
	if err != nil {
		return "", err
	}
	// As cp does, a file is added inside an existing directory.
	if strings.HasSuffix(filepath.ToSlash(inner), "/") || isDirectoryIn(entries, target) {
		target = path.Join(target, base)
	}
	if target == "." {
		target = base
	}
	if isDirectoryIn(entries, target) {
		return "", fmt.Errorf("can not add %q: it is a directory in the archive", target)
	}
	return target, checkParents(entries, target)
}

// cleanEntryPath returns a path as written in archives, or an error if it is outside of the archive.
func cleanEntryPath(p string) (string, error) {
	clean := path.Clean(strings.TrimLeft(filepath.ToSlash(strings.TrimSpace(p)), "/"))
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("the path %q is outside of the archive", p)
	}
	return clean, nil
}

func entryName(f *zip.File) string {
	return path.Clean(strings.TrimLeft(f.Name, "/"))
}

func findEntry(entries []*zip.File, name string) *zip.File {
	for _, f := range entries {
		if entryName(f) == name {
			return f
		}
	}
	return nil
}

func isDirectoryIn(entries []*zip.File, name string) bool {
	for _, f := range entries {
		n := entryName(f)
		if strings.HasPrefix(n, name+"/") || (n == name && f.Mode().IsDir()) {
			return true
		}
	}
	return false
}

// checkParents returns an error if name, or one of the directories containing it, is a symbolic link
// in the archive, or if one of those directories is a file.
func checkParents(entries []*zip.File, name string) error {
	for _, f := range entries {
		n := entryName(f)
		isParent := strings.HasPrefix(name, n+"/")
		if (isParent || n == name) && f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%q crosses a symbolic link in the archive", name)
		}
		if isParent && !f.Mode().IsDir() {
			return fmt.Errorf("can not add %q: %q is a file in the archive", name, n)
		}
	}
	return nil
}

func extractTo(ctx context.Context, f *zip.File, dest string) (err error) {
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer closeKeepingError(out, &err)
	_, err = io.Copy(out, contextReader{ctx, r})
	return err
}

// update writes the new version of every layer, from the innermost, and finally replaces the archive.
func (w *ZipWriter) update(ctx context.Context, zipPath string, tmpDir string, content source, layers []*layer) error {
	zipInfo, err := checkWritable(zipPath)
	if err != nil {
		return err
	}
	for i := len(layers) - 1; i > 0; i-- {
		next := filepath.Join(tmpDir, fmt.Sprintf("%d.out", i))
		out, err := os.Create(next)
		if err != nil {
			return err
		}
		w.ui.Confidentialf("Updating %s: %s", layers[i].name, layers[i].target)
		if err := writeLayer(ctx, out, layers[i], content); err != nil {
			return err
		}
		// A nested archive keeps the permissions it has in the one containing it.
		content = source{path: next, mode: layers[i-1].replaced.Mode().Perm(), modified: time.Now()}
		if content.mode == 0 {
			content.mode = 0644
		}
	}
	w.ui.Confidentialf("Updating %s: %s", layers[0].name, layers[0].target)
	// In the same directory, so that it can replace the archive in a single step.
	out, err := os.CreateTemp(filepath.Dir(zipPath), "."+filepath.Base(zipPath)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := out.Name()
	defer os.Remove(tmp)
	if err := out.Chmod(zipInfo.Mode().Perm()); err != nil {
		w.ui.Confidentialf("Permissions of %s not preserved: %v", zipPath, err)
	}
	if err := writeLayer(ctx, out, layers[0], content); err != nil {
		return err
	}
	// Windows does not replace a file which is still open.
	layers[0].reader.Close()
	return os.Rename(tmp, zipPath)
}

// checkWritable returns an error if the archive is read-only: renaming another file over it would succeed anyway.
func checkWritable(zipPath string) (os.FileInfo, error) {
	f, err := os.OpenFile(zipPath, os.O_WRONLY, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Stat()
}

// writeLayer writes to out, and closes it, the archive of the layer with its target read from content.
func writeLayer(ctx context.Context, out *os.File, l *layer, content source) (err error) {
	defer closeKeepingError(out, &err)
	bw := bufio.NewWriterSize(out, 1<<20)
	zw := zip.NewWriter(bw)
	prefix, err := archivePrefix(l)
	if err != nil {
		return err
	}
	if len(prefix) > 0 {
		if _, err := bw.Write(prefix); err != nil {
			return err
		}
		zw.SetOffset(int64(len(prefix)))
	}
	if err := zw.SetComment(l.reader.Comment); err != nil {
		return err
	}
	done := false
	for _, f := range l.reader.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entryName(f) != l.target {
			if err := copyEntry(zw, f); err != nil {
				return fmt.Errorf("error copying %s: %w", f.Name, err)
			}
			continue
		}
		// An archive could have more entries with the same name: only one is left.
		if !done {
			if err := addFile(ctx, zw, l, content); err != nil {
				return err
			}
			done = true
		}
	}
	if !done {
		if err := addFile(ctx, zw, l, content); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return bw.Flush()
}

// copyEntry copies an entry as it is, without decompressing it.
func copyEntry(zw *zip.Writer, f *zip.File) error {
	if !strings.HasSuffix(f.Name, "/") || f.UncompressedSize64 != 0 {
		return zw.Copy(f)
	}
	// Java tools compress also directories: their empty content takes some bytes, refused by the zip writer.
	header := f.FileHeader
	header.Method = zip.Store
	header.Flags &^= 0x8
	header.CRC32 = 0
	header.CompressedSize64 = 0
	_, err := zw.CreateRaw(&header)
	return err
}

func addFile(ctx context.Context, zw *zip.Writer, l *layer, content source) error {
	in, err := os.Open(content.path)
	if err != nil {
		return err
	}
	defer in.Close()
	header := &zip.FileHeader{Name: l.target, Method: zip.Deflate, Modified: content.modified}
	header.SetMode(content.mode)
	// Some programs, such as Spring Boot, read nested archives only if they are not compressed.
	if isArchiveName(l.target) || (l.replaced != nil && l.replaced.Method == zip.Store) {
		header.Method = zip.Store
	}
	w, err := zw.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, contextReader{ctx, in})
	return err
}

func isArchiveName(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	for _, e := range archiveExtensions {
		if ext == "."+e {
			return true
		}
	}
	return false
}

// archivePrefix returns the data before the first entry, such as the script of a self-executing archive.
func archivePrefix(l *layer) ([]byte, error) {
	var first *zip.File
	var start int64
	for _, f := range l.reader.File {
		offset, err := f.DataOffset()
		if err != nil {
			return nil, err
		}
		if first == nil || offset < start {
			first, start = f, offset
		}
	}
	if first == nil {
		return nil, nil
	}
	f, err := os.Open(l.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data := make([]byte, start)
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, err
	}
	return data[:headerOffset(data)], nil
}

// headerOffset returns where the header of an entry begins, given the data up to the content of the entry.
func headerOffset(data []byte) int {
	const headerLen = 30
	for end := len(data); ; {
		i := bytes.LastIndex(data[:end], []byte("PK\x03\x04"))
		if i < 0 {
			return 0
		}
		if header := data[i:]; len(header) >= headerLen {
			nameLen := int(binary.LittleEndian.Uint16(header[26:]))
			extraLen := int(binary.LittleEndian.Uint16(header[28:]))
			if headerLen+nameLen+extraLen == len(header) {
				return i
			}
		}
		end = i
	}
}

// closeKeepingError closes c, storing the failure in err unless it already holds one.
func closeKeepingError(c io.Closer, err *error) {
	if closeErr := c.Close(); closeErr != nil && *err == nil {
		*err = closeErr
	}
}

// contextReader fails once the context is canceled.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(b)
}
