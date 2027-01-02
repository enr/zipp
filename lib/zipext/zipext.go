// Package zipext creates, extracts and reads zip archives.
package zipext

import (
	"archive/zip"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/enr/go-files/files"
)

// maxLinkTarget is the longest target accepted extracting a symbolic link, far over the limits of file systems.
const maxLinkTarget = 64 * 1024

// WalkFunc is the type of the function called for each file or directory
// visited by Walk.
//
// If there was a problem walking to the file or directory named by path, the
// incoming error will describe the problem and the function can decide how
// to handle that error (and Walk will not descend into that directory). If
// an error is returned, processing stops.
//
// When err is non-nil the file argument may be nil (e.g. when the archive
// cannot be opened). Implementations must guard against a nil file before
// accessing any of its fields.
//
// TODO: this signature requires client code import archive/zip
type WalkFunc func(file *zip.File, err error) error

// walk recursively descends path, calling walkFn.
func walk(fileName string, walkFn WalkFunc) error {
	r, err := zip.OpenReader(fileName)
	if err != nil {
		return walkFn(nil, err)
	}
	defer r.Close()
	for _, f := range r.File {
		err := walkFn(f, nil)
		if err != nil {
			return err
		}
	}
	return nil
}

// Walk walks the zip file rooted at root, calling walkFn for each file or
// directory in the zip, including root.
// All errors that arise visiting files and directories are filtered by walkFn.
func Walk(path string, walkFn WalkFunc) error {
	root := strings.TrimSpace(path)
	_, err := os.Lstat(root)
	if err != nil {
		return walkFn(nil, err)
	}
	return walk(root, walkFn)
}

// IsValidZip checks if the file is detected as zip:
// Java jar, war and ear files are zip
func IsValidZip(maybeZip string) (bool, error) {
	file, err := os.Open(maybeZip)
	if err != nil {
		return false, err
	}
	defer file.Close()

	// Only the first 512 bytes are used to sniff the content type.
	buffer := make([]byte, 512)
	n, err := file.Read(buffer)
	if err != nil && err != io.EOF {
		return false, err
	}

	// Reset the read pointer if necessary.
	if _, err := file.Seek(0, 0); err != nil {
		return false, err
	}

	// Always returns a valid content-type and "application/octet-stream" if no others seemed to match.
	contentType := http.DetectContentType(buffer[:n])
	v := contentType == `application/zip`
	return v, nil
}

// Extract contents of archivePath into the extractPath.
// Files that already exist are not overwritten.
//
// Symbolic links are restored with the target they have in the archive, which can be outside extractPath.
// Nothing is written outside extractPath: an archive trying to do it, even through a link, causes an error.
func Extract(archivePath string, extractPath string) error {
	zipPath := strings.TrimSpace(archivePath)
	destinationPath := strings.TrimSpace(extractPath)
	if zipPath == "" || destinationPath == "" {
		return fmt.Errorf("path or destination is empty")
	}
	if !files.Exists(zipPath) {
		return fmt.Errorf("%s not found", zipPath)
	}
	if !files.IsDir(dirname(destinationPath)) {
		return fmt.Errorf("%s invalid path", destinationPath)
	}
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()
	if err := os.MkdirAll(destinationPath, 0755); err != nil {
		return err
	}
	// The root refuses to follow links leading outside of it.
	root, err := os.OpenRoot(destinationPath)
	if err != nil {
		return err
	}
	defer root.Close()
	// Links are created last, so that no entry of the archive is written through them.
	links := []*zip.File{}
	for _, f := range r.File {
		if f.Mode()&os.ModeSymlink != 0 {
			links = append(links, f)
			continue
		}
		if err := extractEntry(f, root, extractFile); err != nil {
			return err
		}
	}
	for _, f := range links {
		if err := extractEntry(f, root, extractLink); err != nil {
			return err
		}
	}
	return nil
}

func extractEntry(f *zip.File, root *os.Root, extract func(*zip.File, *os.Root, string) error) error {
	// The leading slash is ignored, as if the name was relative to the root.
	name := filepath.Clean(strings.TrimLeft(filepath.FromSlash(f.Name), string(os.PathSeparator)))
	if !filepath.IsLocal(name) {
		return fmt.Errorf("illegal file path in archive: %s", f.Name)
	}
	if f.FileInfo().IsDir() {
		return root.MkdirAll(name, 0755)
	}
	if err := root.MkdirAll(filepath.Dir(name), 0755); err != nil {
		return err
	}
	if _, err := root.Lstat(name); err == nil {
		return nil
	}
	return extract(f, root, name)
}

// closeKeepingError closes c, storing the failure in err unless it already holds one.
func closeKeepingError(c io.Closer, err *error) {
	if closeErr := c.Close(); closeErr != nil && *err == nil {
		*err = closeErr
	}
}

func extractFile(f *zip.File, root *os.Root, name string) (err error) {
	s, err := f.Open()
	if err != nil {
		return err
	}
	defer s.Close()
	d, err := root.Create(name)
	if err != nil {
		return err
	}
	defer closeKeepingError(d, &err)
	_, err = io.Copy(d, s)
	return err
}

func extractLink(f *zip.File, root *os.Root, name string) error {
	s, err := f.Open()
	if err != nil {
		return err
	}
	defer s.Close()
	target, err := io.ReadAll(io.LimitReader(s, maxLinkTarget+1))
	if err != nil {
		return err
	}
	if len(target) > maxLinkTarget {
		return fmt.Errorf("target of symbolic link too long in archive: %s", f.Name)
	}
	return root.Symlink(filepath.FromSlash(string(target)), name)
}

func dirname(path string) string {
	pathIndex := strings.LastIndex(path, "/")
	if pathIndex != -1 {
		return path[:pathIndex]
	}
	return "."
}

func addToZip(fp string, tw *zip.Writer, fi os.FileInfo, internalPath string) error {
	ignoreBrokenSimlink := true
	fr, err := os.Open(fp)
	if err != nil {
		if files.IsSymlink(fp) && ignoreBrokenSimlink {
			return nil
		}
		return err
	}
	defer fr.Close()
	header, err := zip.FileInfoHeader(fi)
	if err != nil {
		return err
	}
	header.Name = internalPath
	header.Method = zip.Deflate
	header.UncompressedSize64 = uint64(fi.Size())
	w, err := tw.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, fr)
	if err != nil {
		return err
	}
	return nil
}

func addLinkToZip(fp string, tw *zip.Writer, fi os.FileInfo, internalPath string) error {
	target, err := os.Readlink(fp)
	if err != nil {
		return err
	}
	header, err := zip.FileInfoHeader(fi)
	if err != nil {
		return err
	}
	header.Name = internalPath
	w, err := tw.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, filepath.ToSlash(target))
	return err
}

// Preferred ReadDir to filepath.Walk because...
// From filepath.Walk docs:
// for very large directories Walk can be inefficient. Walk does not follow symbolic links.
//
// The ancestors are the directories being walked: meeting one of them again means
// that a followed link leads back to it, so it is skipped.
func walkDirectory(startPath string, tw *zip.Writer, basePath2 string, ctx context, ancestors []os.FileInfo) error {
	basePath, err := filepath.Abs(basePath2)
	if err != nil {
		return err
	}
	basePath = filepath.ToSlash(basePath)
	dirPath, err := filepath.Abs(startPath)
	if err != nil {
		return err
	}
	dir, err := os.Open(dirPath)
	if err != nil {
		return err
	}
	defer dir.Close()
	self, err := dir.Stat()
	if err != nil {
		return err
	}
	if containsFile(ancestors, self) {
		return nil
	}
	// The capacity is limited so that sibling directories never share the appended element.
	ancestors = append(ancestors[:len(ancestors):len(ancestors)], self)
	fis, err := dir.Readdir(0)
	if err != nil {
		return err
	}
	for _, fi := range fis {
		curPath := filepath.ToSlash(filepath.Join(dirPath, fi.Name()))
		if err := addEntry(curPath, fi, tw, basePath, ctx, ancestors); err != nil {
			return err
		}
	}
	return nil
}

// addEntry adds to the zip a file, a symbolic link or the contents of a directory.
func addEntry(curPath string, fi os.FileInfo, tw *zip.Writer, basePath string, ctx context, ancestors []os.FileInfo) error {
	internalPath := internalPathOf(curPath, basePath, ctx)
	if fi.Mode()&os.ModeSymlink != 0 {
		if isExcluded(internalPath, ctx.exclusions) {
			return nil
		}
		if !ctx.followSymlinks {
			return addLinkToZip(curPath, tw, fi, internalPath)
		}
		target, err := os.Stat(curPath)
		if err != nil {
			// broken link
			return nil
		}
		fi = target
	}
	if fi.IsDir() {
		return walkDirectory(curPath, tw, basePath, ctx, ancestors)
	}
	// Compared by identity because a link can lead to the zip being written.
	if os.SameFile(fi, ctx.zipInfo) || isExcluded(internalPath, ctx.exclusions) {
		return nil
	}
	return addToZip(curPath, tw, fi, internalPath)
}

func internalPathOf(curPath string, basePath string, ctx context) string {
	baseName := ""
	if ctx.createBaseDir {
		baseName = filepath.Base(basePath)
	}
	return strings.TrimLeft(strings.Replace(curPath, basePath, baseName, 1), "/")
}

func containsFile(fis []os.FileInfo, fi os.FileInfo) bool {
	for _, other := range fis {
		if os.SameFile(other, fi) {
			return true
		}
	}
	return false
}

type context struct {
	createBaseDir  bool
	followSymlinks bool
	zipInfo        os.FileInfo
	exclusions     []*regexp.Regexp
}

// Options changes how CreateWithOptions builds a zip. The zero value is the behavior of Create.
type Options struct {
	// Flat leaves the input directory itself out of the zip, which contains only its contents.
	Flat bool
	// Exclusions are POSIX regular expressions: files whose path in the zip matches one of them are skipped.
	Exclusions []string
	// FollowSymlinks adds the files that symbolic links lead to, even outside the input directory,
	// in place of the links. Do not use it on directories from untrusted sources:
	// a link could add private files to the zip.
	// Broken links, and links leading back to a directory that contains them, are skipped.
	FollowSymlinks bool
}

// CreateFlat build a zip containing inputPath.
// If inputPath is a directory the zip will contain the directory contents
func CreateFlat(inputPath string, zipPath string) error {
	return CreateWithOptions(inputPath, zipPath, Options{Flat: true})
}

// Create build a zip containing inputPath.
// If inputPath is a directory the zip will contain the directory
//
// Symbolic links found in the directory are stored as links, without reading the files they lead to.
// If inputPath itself is a link, it is followed.
func Create(inputPath string, zipPath string) error {
	return CreateWithOptions(inputPath, zipPath, Options{})
}

// CreateExcluding builds a zip containing inputPath but excluding files matching `exclusions` regex.
// If inputPath is a directory the zip will contain the directory
// An error is returned, and no zip is created, if an exclusion is not a valid POSIX regular expression.
func CreateExcluding(inputPath string, zipPath string, exclusions []string) error {
	return CreateWithOptions(inputPath, zipPath, Options{Exclusions: exclusions})
}

// CreateWithOptions builds a zip containing inputPath, as Create does, with the given options.
// An error is returned, and no zip is created, if an exclusion is not a valid POSIX regular expression.
func CreateWithOptions(inputPath string, zipPath string, options Options) error {
	compiled, err := compileExclusions(options.Exclusions)
	if err != nil {
		return err
	}
	ctx := context{
		createBaseDir:  !options.Flat,
		followSymlinks: options.FollowSymlinks,
		exclusions:     compiled,
	}
	return createZip(inputPath, zipPath, ctx)
}

func compileExclusions(exclusions []string) ([]*regexp.Regexp, error) {
	compiled := make([]*regexp.Regexp, 0, len(exclusions))
	for _, ex := range exclusions {
		if ex == "" {
			continue
		}
		r, err := regexp.CompilePOSIX(ex)
		if err != nil {
			return nil, fmt.Errorf("invalid exclusion %q, expected a regular expression: %w", ex, err)
		}
		compiled = append(compiled, r)
	}
	return compiled, nil
}

func isExcluded(inputPath string, exclusions []*regexp.Regexp) bool {
	if inputPath == "" {
		return false
	}
	for _, r := range exclusions {
		if r.MatchString(inputPath) {
			return true
		}
	}
	return false
}

func createZip(inputPath string, zipPath string, ctx context) (err error) {
	inPath := strings.TrimSpace(inputPath)
	outFilePath := strings.TrimSpace(zipPath)
	if inPath == "" || outFilePath == "" {
		return fmt.Errorf("path or destination is empty")
	}
	if !files.Exists(inPath) {
		return fmt.Errorf("invalid path %s", inPath)
	}
	if !files.IsDir(dirname(outFilePath)) {
		return fmt.Errorf("invalid path %s", outFilePath)
	}
	fw, err := os.Create(outFilePath)
	if err != nil {
		return err
	}
	// Closing flushes data to disk: the zip is complete only if it succeeds.
	defer closeKeepingError(fw, &err)
	ctx.zipInfo, err = fw.Stat()
	if err != nil {
		return err
	}
	zw := zip.NewWriter(fw)
	defer closeKeepingError(zw, &err)
	if files.IsDir(inPath) {
		err = walkDirectory(inPath, zw, inPath, ctx, nil)
		if err != nil {
			return err
		}
	} else {
		fi, err := os.Stat(inPath)
		if err != nil {
			return err
		}
		err = addToZip(inPath, zw, fi, filepath.Base(inPath))
		if err != nil {
			return err
		}
	}
	return nil
}
