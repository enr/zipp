// Package zipext creates, extracts and reads zip archives.
package zipext

import (
	"archive/zip"
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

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
// Permissions and modification times are restored; the setuid, setgid and sticky bits are not.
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
	if !files.IsDir(filepath.Dir(filepath.Clean(destinationPath))) {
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
	return extractAll(r.File, root)
}

func extractAll(entries []*zip.File, root *os.Root) error {
	// Links are created last, so that no entry of the archive is written through them.
	links := []*zip.File{}
	directories := []*zip.File{}
	for _, f := range entries {
		if f.Mode()&os.ModeSymlink != 0 {
			links = append(links, f)
			continue
		}
		if f.FileInfo().IsDir() {
			created, err := extractDirectory(f, root)
			if err != nil {
				return err
			}
			if created {
				directories = append(directories, f)
			}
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
	// Adding files to a directory changes its time, and could be forbidden by its permissions.
	for _, f := range slices.Backward(directories) {
		if err := restoreDirectory(f, root); err != nil {
			return err
		}
	}
	return nil
}

// localName returns the path of the entry relative to the destination, or an error if it is outside of it.
func localName(f *zip.File) (string, error) {
	// The leading slash is ignored, as if the name was relative to the root.
	name := filepath.Clean(strings.TrimLeft(filepath.FromSlash(f.Name), string(os.PathSeparator)))
	if !filepath.IsLocal(name) {
		return "", fmt.Errorf("illegal file path in archive: %s", f.Name)
	}
	return name, nil
}

// extractDirectory reports whether the directory has been created, or was already there.
func extractDirectory(f *zip.File, root *os.Root) (bool, error) {
	name, err := localName(f)
	if err != nil {
		return false, err
	}
	if _, err := root.Lstat(name); err == nil {
		return false, root.MkdirAll(name, 0755)
	}
	if err := root.MkdirAll(filepath.Dir(name), 0755); err != nil {
		return false, err
	}
	// The owner can always write until all the files are extracted.
	return true, root.Mkdir(name, permissions(f, 0755)|0700)
}

func restoreDirectory(f *zip.File, root *os.Root) error {
	name, err := localName(f)
	if err != nil {
		return err
	}
	if err := restoreTime(f, root, name); err != nil {
		return err
	}
	perm := permissions(f, 0755)
	if perm&0700 == 0700 {
		return nil
	}
	fi, err := root.Stat(name)
	if err != nil {
		return err
	}
	return root.Chmod(name, fi.Mode().Perm()&perm)
}

// permissions returns the permissions of the entry, or the given ones if the archive has none.
func permissions(f *zip.File, missing os.FileMode) os.FileMode {
	// The permissions of the other systems do not allow to enter directories.
	const unix, darwin = 3, 19
	creator := f.CreatorVersion >> 8
	hasPermissions := creator == unix || creator == darwin
	if perm := f.Mode().Perm(); perm != 0 && (hasPermissions || !f.Mode().IsDir()) {
		return perm
	}
	return missing
}

func restoreTime(f *zip.File, root *os.Root, name string) error {
	modified := f.Modified
	if modified.IsZero() {
		return nil
	}
	if modified.Location() == time.UTC {
		// The archive has no time zone: by convention, it is the local one.
		modified = time.Date(modified.Year(), modified.Month(), modified.Day(),
			modified.Hour(), modified.Minute(), modified.Second(), 0, time.Local)
	}
	return root.Chtimes(name, modified, modified)
}

func extractEntry(f *zip.File, root *os.Root, extract func(*zip.File, *os.Root, string) error) error {
	name, err := localName(f)
	if err != nil {
		return err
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

func extractFile(f *zip.File, root *os.Root, name string) error {
	if err := extractContent(f, root, name); err != nil {
		// A partial file would be taken as good extracting again.
		root.Remove(name)
		return err
	}
	return restoreTime(f, root, name)
}

func extractContent(f *zip.File, root *os.Root, name string) (err error) {
	s, err := f.Open()
	if err != nil {
		return err
	}
	defer s.Close()
	d, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, permissions(f, 0644))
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

// walker adds to a zip the files found in a directory.
type walker struct {
	pipeline   *pipeline
	options    Options
	exclusions []*regexp.Regexp
	// basePath is the input directory, with slashes, and baseName its name in the zip.
	basePath string
	baseName string
	zipInfo  os.FileInfo
	// visited are the directories already added, only for links to follow.
	visited map[string]bool
}

func (w *walker) add(e *entry) error {
	if err := w.pipeline.add(e); err != nil {
		return err
	}
	if w.options.Added != nil {
		w.options.Added(e.header.Name)
	}
	return nil
}

func (w *walker) skip(name string, reason string) {
	if w.options.Skipped != nil {
		w.options.Skipped(name, reason)
	}
}

func (w *walker) addFile(filePath string, fi os.FileInfo, internalPath string) error {
	header, err := zip.FileInfoHeader(fi)
	if err != nil {
		return err
	}
	header.Name = internalPath
	header.Method = zip.Deflate
	return w.add(&entry{header: header, path: filePath, inMemory: fi.Size() <= maxInMemory})
}

func (w *walker) addLink(linkPath string, fi os.FileInfo, internalPath string) error {
	target, err := os.Readlink(linkPath)
	if err != nil {
		return err
	}
	header, err := zip.FileInfoHeader(fi)
	if err != nil {
		return err
	}
	header.Name = internalPath
	return w.add(&entry{header: header, content: []byte(filepath.ToSlash(target))})
}

func (w *walker) addEmptyDirectory(fi os.FileInfo, internalPath string) error {
	header, err := zip.FileInfoHeader(fi)
	if err != nil {
		return err
	}
	header.Name = internalPath + "/"
	return w.add(&entry{header: header})
}

// walk adds the contents of a directory, sorted by name.
//
// The ancestors are the directories being walked: meeting one of them again means
// that a followed link leads back to it, so it is skipped.
func (w *walker) walk(dirPath string, ancestors []os.FileInfo) error {
	internalPath := w.internalPathOf(dirPath)
	// Everything in the directory has a path starting in the same way.
	if internalPath != "" && isExcluded(internalPath+"/", w.exclusions) {
		return nil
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
		w.skip(internalPath, "link to a directory containing it")
		return nil
	}
	// The capacity is limited so that sibling directories never share the appended element.
	ancestors = append(ancestors[:len(ancestors):len(ancestors)], self)
	fis, err := dir.Readdir(0)
	if err != nil {
		return err
	}
	if len(fis) == 0 && internalPath != "" {
		return w.addEmptyDirectory(self, internalPath)
	}
	w.checkRepeated(dirPath, internalPath)
	slices.SortFunc(fis, func(a, b os.FileInfo) int { return strings.Compare(a.Name(), b.Name()) })
	for _, fi := range fis {
		if err := w.visit(filepath.ToSlash(filepath.Join(dirPath, fi.Name())), fi, ancestors); err != nil {
			return err
		}
	}
	return nil
}

// listedDirectory is a directory containing some of the files in Options.Files.
type listedDirectory struct {
	// ancestors are the directory itself and those containing it, starting from the input.
	ancestors []os.FileInfo
	excluded  bool
	// problem is why the files in the directory can not be added, if not empty.
	problem string
}

// addListed adds only the given files, without reading the directories containing them.
func (w *walker) addListed(names []string) error {
	directories := map[string]listedDirectory{}
	for _, name := range names {
		if !filepath.IsLocal(filepath.FromSlash(name)) {
			return fmt.Errorf("illegal path in the files to add: %q", name)
		}
		name = path.Clean(name)
		dir := w.listedDirectory(path.Dir(name), directories)
		if dir.excluded {
			continue
		}
		curPath := path.Join(w.basePath, name)
		internalPath := w.internalPathOf(curPath)
		if dir.problem != "" {
			w.skip(internalPath, dir.problem)
			continue
		}
		fi, err := os.Lstat(curPath)
		if errors.Is(err, os.ErrNotExist) {
			w.skip(internalPath, "not found")
			continue
		}
		if err != nil {
			return err
		}
		if fi.IsDir() {
			w.skip(internalPath, "is a directory")
			continue
		}
		if err := w.visit(curPath, fi, dir.ancestors); err != nil {
			return err
		}
	}
	return nil
}

// listedDirectory checks a directory and those containing it, up to the input. Results are kept in known.
func (w *walker) listedDirectory(name string, known map[string]listedDirectory) listedDirectory {
	if dir, ok := known[name]; ok {
		return dir
	}
	dir := listedDirectory{}
	// The input can be a link, the others can not: it could lead outside of the input.
	stat := os.Stat
	if name != "." {
		dir = w.listedDirectory(path.Dir(name), known)
		stat = os.Lstat
	}
	if !dir.excluded && dir.problem == "" {
		curPath := path.Join(w.basePath, name)
		internalPath := w.internalPathOf(curPath)
		fi, err := stat(curPath)
		switch {
		case internalPath != "" && isExcluded(internalPath+"/", w.exclusions):
			dir.excluded = true
		case err == nil && fi.Mode()&os.ModeSymlink != 0:
			dir.problem = "inside a symbolic link"
		case err != nil || !fi.IsDir():
			dir.problem = "not found"
		default:
			dir.ancestors = append(dir.ancestors[:len(dir.ancestors):len(dir.ancestors)], fi)
		}
	}
	known[name] = dir
	return dir
}

// checkRepeated notices directories reached more than once, which is possible only following links.
func (w *walker) checkRepeated(dirPath string, internalPath string) {
	if !w.options.FollowSymlinks || w.options.Repeated == nil {
		return
	}
	realPath, err := filepath.EvalSymlinks(dirPath)
	if err != nil {
		return
	}
	if w.visited[realPath] {
		w.options.Repeated(internalPath)
	}
	w.visited[realPath] = true
}

// visit adds to the zip a file, a symbolic link or the contents of a directory.
func (w *walker) visit(curPath string, fi os.FileInfo, ancestors []os.FileInfo) error {
	internalPath := w.internalPathOf(curPath)
	if fi.Mode()&os.ModeSymlink != 0 {
		if isExcluded(internalPath, w.exclusions) {
			return nil
		}
		if !w.options.FollowSymlinks {
			return w.addLink(curPath, fi, internalPath)
		}
		target, err := os.Stat(curPath)
		if err != nil {
			w.skip(internalPath, "broken link")
			return nil
		}
		fi = target
	}
	if fi.IsDir() {
		return w.walk(curPath, ancestors)
	}
	// Compared by identity because a link can lead to the zip being written.
	if os.SameFile(fi, w.zipInfo) || isExcluded(internalPath, w.exclusions) {
		return nil
	}
	if isSpecial(fi) {
		w.skip(internalPath, "not a regular file")
		return nil
	}
	return w.addFile(curPath, fi, internalPath)
}

func (w *walker) internalPathOf(curPath string) string {
	return path.Join(w.baseName, strings.TrimLeft(strings.TrimPrefix(curPath, w.basePath), "/"))
}

// isSpecial reports whether fi is a pipe, a socket or a device: reading it could fail or never end.
func isSpecial(fi os.FileInfo) bool {
	return fi.Mode()&(os.ModeNamedPipe|os.ModeSocket|os.ModeDevice|os.ModeCharDevice) != 0
}

// baseNameOf returns the name in the zip of a directory, which for the root of the file system is "root".
func baseNameOf(dirPath string) string {
	name := filepath.Base(dirPath)
	if name == string(os.PathSeparator) {
		return "root"
	}
	return name
}

func containsFile(fis []os.FileInfo, fi os.FileInfo) bool {
	for _, other := range fis {
		if os.SameFile(other, fi) {
			return true
		}
	}
	return false
}

// Options changes how CreateWithOptions builds a zip. The zero value is the behavior of Create.
type Options struct {
	// Flat leaves the input directory itself out of the zip, which contains only its contents.
	Flat bool
	// Exclusions are POSIX regular expressions: files whose path in the zip matches one of them are skipped.
	// A directory is skipped, without being read, if its path followed by a slash matches.
	Exclusions []string
	// FollowSymlinks adds the files that symbolic links lead to, even outside the input directory,
	// in place of the links. Do not use it on directories from untrusted sources:
	// a link could add private files to the zip.
	// Broken links, and links leading back to a directory that contains them, are skipped.
	// A directory reached through several links is added once for each of them: when directories
	// link to each other the zip can become much larger than the input.
	FollowSymlinks bool
	// Files, if not nil, are the only files added: slash separated paths relative to the input, which must be a directory.
	// Exclusions still apply. Files that do not exist, directories, and files reached through a symbolic link
	// to a directory are skipped. With FollowSymlinks, a listed link to a directory adds all its contents.
	Files []string
	// NoOverwrite returns an error matching fs.ErrExist if the zip already exists, instead of replacing it.
	NoOverwrite bool
	// Context stops the creation when canceled. Nil means that it can not be stopped.
	Context context.Context
	// Added, if set, is called with the path in the zip of every entry.
	Added func(name string)
	// Skipped, if set, is called for every file left out for a reason other than Exclusions:
	// pipes, sockets and devices, those in Files that can not be added and, following links,
	// those that are broken or form a cycle.
	Skipped func(name string, reason string)
	// Repeated, if set, is called following links with the path in the zip of every directory
	// already added with another path, before adding its contents again.
	Repeated func(name string)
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
// Pipes, sockets and devices are left out.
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
	return createZip(inputPath, zipPath, options, compiled)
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

func createZip(inputPath string, zipPath string, options Options, exclusions []*regexp.Regexp) (err error) {
	inPath := strings.TrimSpace(inputPath)
	outFilePath := strings.TrimSpace(zipPath)
	if inPath == "" || outFilePath == "" {
		return fmt.Errorf("path or destination is empty")
	}
	inInfo, err := os.Stat(inPath)
	if err != nil {
		return fmt.Errorf("invalid path %s: %w", inPath, err)
	}
	if isSpecial(inInfo) {
		return fmt.Errorf("%s is not a regular file or a directory", inPath)
	}
	if !files.IsDir(filepath.Dir(outFilePath)) {
		return fmt.Errorf("invalid path %s", outFilePath)
	}
	fw, isNew, err := createOutput(outFilePath, options.NoOverwrite)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil && isNew {
			os.Remove(outFilePath)
		}
	}()
	// Closing flushes data to disk: the zip is complete only if it succeeds.
	defer closeKeepingError(fw, &err)
	zipInfo, err := fw.Stat()
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(fw, 1<<20)
	zw := zip.NewWriter(bw)
	parent := options.Context
	if parent == nil {
		parent = context.Background()
	}
	w := &walker{
		pipeline:   newPipeline(parent, zw),
		options:    options,
		exclusions: exclusions,
		zipInfo:    zipInfo,
		visited:    map[string]bool{},
	}
	if err := w.pipeline.close(w.addInput(inPath, inInfo)); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return bw.Flush()
}

// createOutput opens the zip to write, and reports whether the file did not exist.
func createOutput(zipPath string, noOverwrite bool) (*os.File, bool, error) {
	fw, err := os.OpenFile(zipPath, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0666)
	if err == nil || noOverwrite || !errors.Is(err, os.ErrExist) {
		return fw, true, err
	}
	fw, err = os.Create(zipPath)
	return fw, false, err
}

func (w *walker) addInput(inPath string, fi os.FileInfo) error {
	if !fi.IsDir() {
		if w.options.Files != nil {
			return fmt.Errorf("%s is not a directory: it can not contain the files to add", inPath)
		}
		return w.addFile(inPath, fi, filepath.Base(inPath))
	}
	absPath, err := filepath.Abs(inPath)
	if err != nil {
		return err
	}
	w.basePath = filepath.ToSlash(absPath)
	if !w.options.Flat {
		w.baseName = baseNameOf(absPath)
	}
	if w.options.Files != nil {
		return w.addListed(w.options.Files)
	}
	return w.walk(w.basePath, nil)
}
