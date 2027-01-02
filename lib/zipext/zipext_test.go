package zipext

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/ioutil"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/enr/go-files/files"
)

type testpair struct {
	filesPath string
	zipPath   string
}

var invalidCreateExtractArgs = []testpair{
	{"", ""},
	{".notfound", "test.zip"},
	{".", ".nothere/test.zip"},
}

func TestCreateErrors(t *testing.T) {
	for _, pair := range invalidCreateExtractArgs {
		err := Create(pair.filesPath, pair.zipPath)
		if err == nil {
			t.Errorf("Expected error but got nil for paths '%s' '%s'", pair.filesPath, pair.zipPath)
		}
	}
}

func TestExtractErrors(t *testing.T) {
	for _, pair := range invalidCreateExtractArgs {
		err := Extract(pair.zipPath, pair.filesPath)
		if err == nil {
			t.Errorf("Expected error but got nil for paths '%s' '%s'", pair.zipPath, pair.filesPath)
		}
	}
}

func TestExtractInvalidZip(t *testing.T) {
	p := `testdata/not-a-zip.zip`
	o := `output/unzip`
	err := Extract(p, o)
	if err == nil {
		t.Errorf("Expected error but got nil for paths '%s' '%s'", p, o)
	}
}

func TestIsValidZip(t *testing.T) {
	p := `testdata/not-a-zip.zip`
	valid, err := IsValidZip(p)
	if err != nil {
		t.Errorf("got error checking for invalid zip '%s'", p)
	}
	if valid {
		t.Errorf("invalid zip '%s' considered valid", p)
	}
}

var invalidWalkArgs = []string{
	"",
	"   ",
	".",
	"notactuallya.zip",
}

func TestWalkErrors(t *testing.T) {
	for _, path := range invalidWalkArgs {
		err := Walk(path, func(f *zip.File, err error) error {
			if err != nil {
				return err
			}
			return nil
		})
		if err == nil {
			t.Errorf("Expected error got nil for path %s", path)
		}
	}
}

func TestWalkCallsFuncOnOpenError(t *testing.T) {
	// testdata/not-a-zip.zip exists on disk so os.Lstat succeeds,
	// but zip.OpenReader fails — walkFn must still be called.
	called := false
	err := Walk("testdata/not-a-zip.zip", func(f *zip.File, err error) error {
		called = true
		return err
	})
	if err == nil {
		t.Error("expected error walking a non-zip file, got nil")
	}
	if !called {
		t.Error("walkFn was not called for zip.OpenReader error; all errors must be passed through walkFn")
	}
}

type testex struct {
	input      string
	exclusions []string
	expected   bool
}

var exclusionsTests = []testex{
	{"", []string{""}, false},
	// prefix
	{"target/test/foo", []string{"target/*"}, true},
	{"target/test/foo", []string{"^target"}, true},
	{"target/test/foo", []string{"/target/*"}, false},
	{"target/test/foo", []string{"/target/"}, false},
	{"targettest/foo.java", []string{"target*"}, true},
	{"targettest/foo.java", []string{"target"}, true},
	{"targettest/foo.java", []string{`target/`}, false},
	// extensions
	{"target/test/foo.java", []string{".java$"}, true},
	{"target/test/foo.java", []string{"\\.java$"}, true},
	{"target/test/foo.java", []string{`java$`}, true},
	{"target/test/foo.javaz", []string{`java$`}, false},
	{"target/test/foojavabla", []string{`.*(java)`}, true},
	{"target/test/foojava", []string{`.*\.(java)$`}, false},
	{"target/test/foo.java", []string{`.*\.(java)$`}, true},
	// middle
	{"targettest/foo.java", []string{`foo\.`}, true},
	{"targettest/foojava", []string{`foo\.`}, false},
	{"target/test/foojava", []string{`/test/`}, true},
}

func TestIsExcluded(t *testing.T) {
	var actual bool
	for _, ex := range exclusionsTests {
		compiled, err := compileExclusions(ex.exclusions)
		if err != nil {
			t.Fatal(err)
		}
		actual = isExcluded(ex.input, compiled)
		if actual != ex.expected {
			t.Errorf("Expected %v but got %v for isExcluded '%s' %v", ex.expected, actual, ex.input, ex.exclusions)
		}
	}
}

// Test for Create, Walk and Extract functions.
func TestCreateWalkExtract(t *testing.T) {
	testdataDir := "testdata"
	contents := fmt.Sprintf("%s/files", testdataDir)
	outputDir := "output"
	zipPath := fmt.Sprintf("%s/TestCreate_01.zip", outputDir)
	unzipDir := fmt.Sprintf("%s/unzip", outputDir)

	// clean paths
	deleteFile(zipPath, t)
	createDir(outputDir, t)
	createDir(unzipDir, t)

	// check which/how many files will be putted in the zip
	testfiles := make([]string, 1)
	filepath.Walk(contents, func(path string, info os.FileInfo, err error) error {
		if isFileOrLink(info) {
			c := strings.TrimLeft(strings.Replace(filepath.ToSlash(path), testdataDir, "", 1), "/")
			testfiles = append(testfiles, c)
		}
		return nil
	})

	// create the zip
	err := Create(contents, zipPath)
	if err != nil {
		t.Errorf("error in Create(%s,%s): %s %s", contents, zipPath, reflect.TypeOf(err), err.Error())
	}

	// walk the created zip file and register contents
	zipfiles := make([]string, 1)
	Walk(zipPath, func(f *zip.File, err error) error {
		zipfiles = append(zipfiles, f.Name)
		return nil
	})

	// verify that zip contents are the expected files
	testfilesNum := len(testfiles)
	zipfilesNum := len(zipfiles)
	if testfilesNum != zipfilesNum {
		t.Errorf("expected len zipfiles %d but found %d", testfilesNum, zipfilesNum)
	}
	for _, tf := range testfiles {
		if !slices.Contains(zipfiles, tf) {
			t.Errorf(`expected "%s" not found in zip`, tf)
		}
	}

	// create a tmp dir where to put the extracted files
	extractPath, err := ioutil.TempDir(unzipDir, "TestCreateWalkExtract-")
	if err != nil {
		t.Error("error creating extract tempdir")
	}

	// actually extract files from the zip
	err = Extract(zipPath, extractPath)
	if err != nil {
		t.Errorf("error in Extract(%s,%s): %s %s", zipPath, unzipDir, reflect.TypeOf(err), err.Error())
	}

	// verify extracted files are the expected files
	extractfiles := make([]string, 1)
	filepath.Walk(extractPath, func(path string, info os.FileInfo, err error) error {
		if isFileOrLink(info) {
			c := strings.TrimLeft(strings.Replace(filepath.ToSlash(path), filepath.ToSlash(extractPath), "", 1), "/")
			extractfiles = append(extractfiles, c)
		}
		return nil
	})
	extractfilesNum := len(extractfiles)
	if testfilesNum != extractfilesNum {
		t.Errorf("expected len extractfiles %d but found %d", testfilesNum, extractfilesNum)
	}
	for _, tf := range testfiles {
		if !slices.Contains(extractfiles, tf) {
			t.Errorf(`expected "%s" not found in extracted files`, tf)
		}
	}
}

func TestCreateFlat(t *testing.T) {
	testdataDir := "testdata"
	contents := fmt.Sprintf("%s/files", testdataDir)
	outputDir := "output"
	zipPath := fmt.Sprintf("%s/TestCreate_01.zip", outputDir)

	// clean paths
	deleteFile(zipPath, t)
	createDir(outputDir, t)

	// check which/how many files will be putted in the zip
	testfiles := make([]string, 1)
	filepath.Walk(contents, func(path string, info os.FileInfo, err error) error {
		if isFileOrLink(info) {
			c := strings.TrimLeft(strings.Replace(filepath.ToSlash(path), contents, "", 1), "/")
			testfiles = append(testfiles, c)
		}
		return nil
	})

	// create the zip
	err := CreateFlat(contents, zipPath)
	if err != nil {
		t.Errorf("error in Create(%s,%s): %s %s", contents, zipPath, reflect.TypeOf(err), err.Error())
	}

	valid, err := IsValidZip(zipPath)
	if err != nil {
		t.Errorf("error checking for validity: %s: %v", zipPath, err)
	}
	if !valid {
		t.Errorf("created invalid zip: %s", zipPath)
	}

	// walk the created zip file and register contents
	zipfiles := make([]string, 1)
	Walk(zipPath, func(f *zip.File, err error) error {
		zipfiles = append(zipfiles, f.Name)
		return nil
	})

	// verify that zip contents are the expected files
	testfilesNum := len(testfiles)
	zipfilesNum := len(zipfiles)
	if testfilesNum != zipfilesNum {
		t.Errorf("expected len zipfiles %d but found %d", testfilesNum, zipfilesNum)
	}
	for _, tf := range testfiles {
		if !slices.Contains(zipfiles, tf) {
			t.Errorf(`expected "%s" not found in zip`, tf)
		}
	}
}

func TestCreateSingleFile(t *testing.T) {
	contents := "testdata/files/01.txt"
	outputDir := "output"
	zipPath := fmt.Sprintf("%s/TestCreate_02.zip", outputDir)

	// clean paths
	deleteFile(zipPath, t)
	createDir(outputDir, t)

	// create the zip
	err := CreateFlat(contents, zipPath)
	if err != nil {
		t.Errorf("error in Create(%s,%s): %s %s", contents, zipPath, reflect.TypeOf(err), err.Error())
	}

	// walk the created zip file and register contents
	zipfiles := []string{}
	Walk(zipPath, func(f *zip.File, err error) error {
		zipfiles = append(zipfiles, f.Name)
		return nil
	})
	// verify that zip contents are the expected file
	zipfilesNum := len(zipfiles)
	if 1 != zipfilesNum {
		t.Errorf("expected len zipfiles 1 but found %d", zipfilesNum)
	}
	zf := zipfiles[0]
	if zf != "01.txt" {
		t.Errorf(`expected zip containing "01.txt" but found "%s"`, zf)
	}
}

func TestExtractToNewDirectory(t *testing.T) {
	createDir("output", t)

	zipPath := filepath.Join("output", "test-new-dir.zip")
	defer os.Remove(zipPath)
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	w, _ := zw.Create("hello.txt")
	if _, err := w.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	zw.Close()
	zf.Close()

	destDir := filepath.Join("output", "extract-new-dest")
	defer os.RemoveAll(destDir)

	if err := Extract(zipPath, destDir); err != nil {
		t.Errorf("Extract to non-existent destination failed: %v", err)
	}
	if !files.IsDir(destDir) {
		t.Error("destination directory was not created")
	}
	if !files.Exists(filepath.Join(destDir, "hello.txt")) {
		t.Error("expected hello.txt not found in extracted directory")
	}
}

func TestExtractDirectoryEntries(t *testing.T) {
	createDir("output", t)

	zipPath := filepath.Join("output", "test-dir-entries.zip")
	defer os.Remove(zipPath)
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	// explicit directory entry
	zw.Create("subdir/")
	// file inside that directory
	w, _ := zw.Create("subdir/nested.txt")
	if _, err := w.Write([]byte("nested")); err != nil {
		t.Fatal(err)
	}
	zw.Close()
	zf.Close()

	destDir, err := ioutil.TempDir("output", "dir-entries-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(destDir)

	if err := Extract(zipPath, destDir); err != nil {
		t.Errorf("Extract with directory entries failed: %v", err)
	}
	if !files.IsDir(filepath.Join(destDir, "subdir")) {
		t.Error("subdir was not created as a directory")
	}
	if !files.Exists(filepath.Join(destDir, "subdir", "nested.txt")) {
		t.Error("subdir/nested.txt was not extracted")
	}
}

func TestExtractZipSlip(t *testing.T) {
	createDir("output", t)
	destDir, err := ioutil.TempDir("output", "zipslip-dest-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(destDir)

	zipPath := filepath.Join("output", "zipslip.zip")
	defer os.Remove(zipPath)

	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	w, err := zw.Create("../../evil.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("evil")); err != nil {
		t.Fatal(err)
	}
	zw.Close()
	zf.Close()

	escapedPath := filepath.Join(filepath.Dir(filepath.Dir(destDir)), "evil.txt")
	defer os.Remove(escapedPath) // ensure cleanup even if the old behaviour resurfaces
	err = Extract(zipPath, destDir)
	if err == nil {
		t.Error("expected error for zip slip path traversal, got nil")
	}
	if files.Exists(escapedPath) {
		t.Error("zip slip: file was written outside the destination directory")
	}
}

func TestCreateExcludingInvalidRegex(t *testing.T) {
	zipPath := filepath.Join(t.TempDir(), "invalid-regex.zip")
	err := CreateExcluding("testdata/files", zipPath, []string{"*.log"})
	if err == nil || !strings.Contains(err.Error(), "*.log") {
		t.Errorf("expected an error naming the invalid exclusion, got %v", err)
	}
	if files.Exists(zipPath) {
		t.Error("zip created despite the invalid exclusion")
	}
}

func TestCreateWriteError(t *testing.T) {
	// every write to /dev/full fails as if the disk were full
	const full = "/dev/full"
	if !files.Exists(full) {
		t.Skip("no " + full)
	}
	if err := Create("testdata/files", full); err == nil {
		t.Error("expected an error creating a zip on a full disk, got nil")
	}
}

// symlink creates a link, skipping the test where that is not permitted, as on some Windows systems.
func symlink(t *testing.T, target string, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create symbolic links: %v", err)
	}
}

func writeFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

// isFileOrLink reports whether an archive is expected to have an entry for the file.
func isFileOrLink(info os.FileInfo) bool {
	return info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0
}

// zipContents maps the name of each entry to its content, or to "-> " and the target for links.
func zipContents(t *testing.T, zipPath string) map[string]string {
	t.Helper()
	contents := map[string]string{}
	err := Walk(zipPath, func(f *zip.File, err error) error {
		if err != nil {
			return err
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		defer r.Close()
		b, err := io.ReadAll(r)
		if _, found := contents[f.Name]; found {
			t.Errorf("duplicate entry %s", f.Name)
		}
		contents[f.Name] = string(b)
		if f.Mode()&os.ModeSymlink != 0 {
			contents[f.Name] = "-> " + string(b)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return contents
}

// linksProject creates, in a directory also containing "outside/b.txt", a project with links of every kind.
func linksProject(t *testing.T) string {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	writeFile(t, filepath.Join(project, "src", "a.txt"), "a")
	writeFile(t, filepath.Join(root, "outside", "b.txt"), "b")
	symlink(t, "src", filepath.Join(project, "dirlink"))
	symlink(t, filepath.Join("src", "a.txt"), filepath.Join(project, "filelink"))
	symlink(t, filepath.Join("..", "outside"), filepath.Join(project, "outlink"))
	symlink(t, "missing", filepath.Join(project, "broken"))
	return project
}

func TestCreateSymlinks(t *testing.T) {
	project := linksProject(t)
	tests := []struct {
		name     string
		create   func(zipPath string) error
		expected map[string]string
	}{
		{"Create", func(z string) error { return Create(project, z) }, map[string]string{
			"project/src/a.txt": "a", "project/dirlink": "-> src", "project/filelink": "-> src/a.txt",
			"project/outlink": "-> ../outside", "project/broken": "-> missing"}},
		{"CreateFlat", func(z string) error { return CreateFlat(project, z) }, map[string]string{
			"src/a.txt": "a", "dirlink": "-> src", "filelink": "-> src/a.txt",
			"outlink": "-> ../outside", "broken": "-> missing"}},
		{"CreateExcluding", func(z string) error { return CreateExcluding(project, z, []string{"link$"}) }, map[string]string{
			"project/src/a.txt": "a", "project/broken": "-> missing"}},
		{"follow", func(z string) error { return CreateWithOptions(project, z, Options{FollowSymlinks: true}) }, map[string]string{
			"project/src/a.txt": "a", "project/dirlink/a.txt": "a", "project/filelink": "a", "project/outlink/b.txt": "b"}},
		{"follow excluding", func(z string) error {
			return CreateWithOptions(project, z, Options{Flat: true, FollowSymlinks: true, Exclusions: []string{"outlink$"}})
		}, map[string]string{"src/a.txt": "a", "dirlink/a.txt": "a", "filelink": "a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			zipPath := filepath.Join(t.TempDir(), "out.zip")
			if err := tt.create(zipPath); err != nil {
				t.Fatal(err)
			}
			if actual := zipContents(t, zipPath); !reflect.DeepEqual(actual, tt.expected) {
				t.Errorf("expected %v, got %v", tt.expected, actual)
			}
		})
	}
}

func TestCreateFollowingSymlinkCycles(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	writeFile(t, filepath.Join(project, "src", "a.txt"), "a")
	symlink(t, "..", filepath.Join(project, "src", "up"))
	symlink(t, "self", filepath.Join(project, "self"))
	// leads to the parent of the project, where the zip is being written
	symlink(t, "..", filepath.Join(project, "parent"))

	zipPath := filepath.Join(root, "out.zip")
	if err := CreateWithOptions(project, zipPath, Options{FollowSymlinks: true}); err != nil {
		t.Fatal(err)
	}
	expected := map[string]string{"project/src/a.txt": "a"}
	if actual := zipContents(t, zipPath); !reflect.DeepEqual(actual, expected) {
		t.Errorf("expected %v, got %v", expected, actual)
	}
}

func TestExtractSymlinks(t *testing.T) {
	project := linksProject(t)
	tmp := t.TempDir()
	first := filepath.Join(tmp, "first.zip")
	second := filepath.Join(tmp, "second.zip")
	extracted := filepath.Join(tmp, "extracted")
	if err := CreateFlat(project, first); err != nil {
		t.Fatal(err)
	}
	// what already exists is kept, so extracting again is not an error
	for i := 0; i < 2; i++ {
		if err := Extract(first, extracted); err != nil {
			t.Fatal(err)
		}
	}
	if err := CreateFlat(extracted, second); err != nil {
		t.Fatal(err)
	}
	expected, actual := zipContents(t, first), zipContents(t, second)
	if !reflect.DeepEqual(actual, expected) {
		t.Errorf("expected %v, got %v", expected, actual)
	}
}

func TestExtractDoesNotWriteThroughSymlinks(t *testing.T) {
	tmp := t.TempDir()
	outside := filepath.Join(tmp, "outside")
	createDir(outside, t)
	symlink(t, outside, filepath.Join(tmp, "probe"))

	zipPath := filepath.Join(tmp, "hostile.zip")
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	link := &zip.FileHeader{Name: "dir"}
	link.SetMode(os.ModeSymlink | 0777)
	for _, entry := range []struct {
		header  *zip.FileHeader
		content string
	}{
		{link, outside},
		{&zip.FileHeader{Name: "dir/evil.txt"}, "evil"},
	} {
		w, err := zw.CreateHeader(entry.header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, entry.content); err != nil {
			t.Fatal(err)
		}
	}
	zw.Close()
	zf.Close()

	clean := filepath.Join(tmp, "clean")
	if err := Extract(zipPath, clean); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	// the link is already there, for example from another archive
	prepared := filepath.Join(tmp, "prepared")
	createDir(prepared, t)
	symlink(t, outside, filepath.Join(prepared, "dir"))
	if err := Extract(zipPath, prepared); err == nil {
		t.Error("expected an error writing through a link, got nil")
	}
	if files.Exists(filepath.Join(outside, "evil.txt")) {
		t.Error("file written outside the destination directory")
	}
}

func deleteFile(path string, t *testing.T) {
	if files.Exists(path) {
		err := os.Remove(path)
		if err != nil {
			t.Error("error deleting path", path)
		}
	}
}

func createDir(path string, t *testing.T) {
	err := os.MkdirAll(path, 0777)
	if err != nil {
		t.Error("error creating directory", path)
	}
}

func TestCreateManyFiles(t *testing.T) {
	project := filepath.Join(t.TempDir(), "project")
	expected := map[string]string{}
	for i := 0; i < 200; i++ {
		content := strings.Repeat(fmt.Sprint(i), i*10)
		if i%50 == 0 {
			// more than what is compressed in memory
			content = strings.Repeat(fmt.Sprintf("%07d\n", i), maxInMemory/4)
		}
		name := fmt.Sprintf("%d/%d.txt", i%7, i)
		writeFile(t, filepath.Join(project, name), content)
		expected["project/"+name] = content
	}
	added := 0
	zipPath := filepath.Join(t.TempDir(), "out.zip")
	if err := CreateWithOptions(project, zipPath, Options{Added: func(string) { added++ }}); err != nil {
		t.Fatal(err)
	}
	if actual := zipContents(t, zipPath); !reflect.DeepEqual(actual, expected) {
		t.Errorf("unexpected contents: %d entries, expected %d", len(actual), len(expected))
	}
	if added != len(expected) {
		t.Errorf("expected %d entries added, got %d", len(expected), added)
	}
}

func TestCreateDirectories(t *testing.T) {
	project := filepath.Join(t.TempDir(), "project")
	writeFile(t, filepath.Join(project, "a.txt"), "a")
	writeFile(t, filepath.Join(project, "modules", "b.txt"), "b")
	createDir(filepath.Join(project, "empty"), t)
	zipPath := filepath.Join(t.TempDir(), "out.zip")
	if err := CreateExcluding(project, zipPath, []string{"modules/"}); err != nil {
		t.Fatal(err)
	}
	expected := map[string]string{"project/a.txt": "a", "project/empty/": ""}
	if actual := zipContents(t, zipPath); !reflect.DeepEqual(actual, expected) {
		t.Errorf("expected %v, got %v", expected, actual)
	}
}

func TestCreateFailures(t *testing.T) {
	project := filepath.Join(t.TempDir(), "project")
	writeFile(t, filepath.Join(project, "a.txt"), "a")

	existing := filepath.Join(t.TempDir(), "existing.zip")
	writeFile(t, existing, "existing")
	if err := CreateWithOptions(project, existing, Options{NoOverwrite: true}); !errors.Is(err, os.ErrExist) {
		t.Errorf("expected fs.ErrExist, got %v", err)
	}
	if b, _ := os.ReadFile(existing); string(b) != "existing" {
		t.Error("existing file changed")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	canceled := filepath.Join(t.TempDir(), "canceled.zip")
	if err := CreateWithOptions(project, canceled, Options{Context: ctx}); !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled, got %v", err)
	}
	if files.Exists(canceled) {
		t.Error("incomplete zip left")
	}
}

// writeZip creates a zip with one stored entry, returning its bytes.
func writeZip(t *testing.T, zipPath string, header *zip.FileHeader, content string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, err := zw.CreateHeader(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, content); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	writeFile(t, zipPath, b.String())
	return b.Bytes()
}

func TestExtractCorruptedLeavesNoFile(t *testing.T) {
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "a.zip")
	good := writeZip(t, zipPath, &zip.FileHeader{Name: "a.txt"}, "CONTENT")
	writeFile(t, zipPath, strings.Replace(string(good), "CONTENT", "CORRUPT", 1))
	// a partial file would make the second call succeed
	for i := 0; i < 2; i++ {
		if err := Extract(zipPath, filepath.Join(tmp, "out")); !errors.Is(err, zip.ErrChecksum) {
			t.Errorf("expected a checksum error, got %v", err)
		}
	}
}

func TestExtractRestoresMetadata(t *testing.T) {
	tmp := t.TempDir()
	project := filepath.Join(tmp, "project")
	script := filepath.Join(project, "dir", "run.sh")
	writeFile(t, script, "x")
	createDir(filepath.Join(project, "readonly"), t)
	date := time.Date(2020, 1, 2, 3, 4, 6, 0, time.UTC)
	for path, mode := range map[string]os.FileMode{script: 0750, filepath.Join(project, "readonly"): 0555} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, date, date); err != nil {
			t.Fatal(err)
		}
	}
	zipPath := filepath.Join(tmp, "a.zip")
	if err := CreateFlat(project, zipPath); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(tmp, "out")
	if err := Extract(zipPath, out+"/"); err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]os.FileMode{"dir/run.sh": 0750, "readonly": 0555} {
		fi, err := os.Stat(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		if !fi.ModTime().Equal(date) {
			t.Errorf("%s: unexpected date %v", name, fi.ModTime())
		}
		if os.PathSeparator == '/' && fi.Mode().Perm() != mode {
			t.Errorf("%s: unexpected permissions %v", name, fi.Mode())
		}
	}
}

func TestCreateListedFiles(t *testing.T) {
	project := filepath.Join(t.TempDir(), "project")
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret"), "secret")
	for _, name := range []string{"a", "b", "sub/c", "sub/d", "skip/e", "dir/f"} {
		writeFile(t, filepath.Join(project, name), name)
	}
	symlink(t, outside, filepath.Join(project, "out"))
	symlink(t, "dir", filepath.Join(project, "dirlink"))
	symlink(t, "..", filepath.Join(project, "sub", "loop"))
	listed := []string{"a", "sub/c", "skip/e", "dir", "missing", "a/x", "out/secret", "dirlink"}
	create := func(options Options) (map[string]string, map[string]string, error) {
		skipped := map[string]string{}
		options.Skipped = func(name string, reason string) { skipped[name] = reason }
		zipPath := filepath.Join(t.TempDir(), "test.zip")
		if err := CreateWithOptions(project, zipPath, options); err != nil {
			return nil, nil, err
		}
		return zipContents(t, zipPath), skipped, nil
	}

	contents, skipped, err := create(Options{Files: listed, Exclusions: []string{"/skip/$"}})
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]string{"project/a": "a", "project/sub/c": "sub/c", "project/dirlink": "-> dir"}
	if !maps.Equal(contents, expected) {
		t.Errorf("got %v, expected %v", contents, expected)
	}
	expected = map[string]string{
		"project/dir":        "is a directory",
		"project/missing":    "not found",
		"project/a/x":        "not found",
		"project/out/secret": "inside a symbolic link",
	}
	if !maps.Equal(skipped, expected) {
		t.Errorf("got skipped %v, expected %v", skipped, expected)
	}

	contents, skipped, err = create(Options{Files: []string{"dirlink", "out/secret", "sub/loop"}, FollowSymlinks: true, Flat: true})
	if err != nil {
		t.Fatal(err)
	}
	if expected := map[string]string{"dirlink/f": "dir/f"}; !maps.Equal(contents, expected) {
		t.Errorf("got %v, expected %v", contents, expected)
	}
	if skipped["out/secret"] == "" || skipped["sub/loop"] == "" {
		t.Errorf("unexpected skipped files %v", skipped)
	}

	if contents, _, err = create(Options{Files: []string{}}); err != nil || len(contents) != 0 {
		t.Errorf("got %v and error %v, expected an empty zip", contents, err)
	}
	if _, _, err = create(Options{Files: []string{"../other"}}); err == nil {
		t.Error("expected an error for a path outside of the input")
	}
	if err = CreateWithOptions(filepath.Join(project, "a"), filepath.Join(t.TempDir(), "a.zip"), Options{Files: []string{"a"}}); err == nil {
		t.Error("expected an error for an input that is not a directory")
	}
}

func TestCreateFollowingLinksReportsRepeated(t *testing.T) {
	project := filepath.Join(t.TempDir(), "project")
	writeFile(t, filepath.Join(project, "a", "a.txt"), "a")
	symlink(t, "a", filepath.Join(project, "b"))
	repeated := []string{}
	options := Options{FollowSymlinks: true, Repeated: func(name string) { repeated = append(repeated, name) }}
	if err := CreateWithOptions(project, filepath.Join(t.TempDir(), "out.zip"), options); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(repeated, []string{"project/b"}) {
		t.Errorf("unexpected repeated directories %v", repeated)
	}
}
