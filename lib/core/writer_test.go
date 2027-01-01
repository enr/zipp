package core

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"testing"

	"github.com/enr/go-files/files"
	"github.com/enr/zipp/lib/zipext"
)

func TestRun(t *testing.T) {
	salt := Timestamp()
	readme, _ := filepath.Abs(`../../README.md`)
	testBaseDir, _ := filepath.Abs(`../../test`)
	origFile := filepath.Join(testBaseDir, `data`, `corporate.ear`)
	testFile := filepath.Join(testBaseDir, `work`, fmt.Sprintf(`corporate-%s.ear`, salt))

	ex := files.Exists(testFile)
	if ex {
		err := os.Remove(testFile)
		if err != nil {
			t.Error(err)
		}
	}
	err := copyFile(origFile, testFile, t)
	if err != nil {
		t.Error(err)
	}
	ui := NewUI(VerbosityVerbose)
	sut := NewZipWriter(ui)

	innerPathLastToken := fmt.Sprintf(`com/example/readme-%s.md`, salt)
	request := WriterRequest{
		FileToAdd: readme,
		InnerPath: fmt.Sprintf(`webapp.war#WEB-INF/lib/library.jar#%s`, innerPathLastToken),
		ZipPath:   testFile,
	}

	err = sut.Write(request)
	if err != nil {
		t.Error(err)
	}

	tmp, err := extractToTmp(testFile)
	if err != nil {
		t.Error(err)
	}

	wf := path.Join(tmp, `webapp.war`)

	tmp, err = extractToTmp(wf)
	if err != nil {
		t.Error(err)
	}

	lf := path.Join(tmp, `WEB-INF/lib/library.jar`)

	tmp, err = extractToTmp(lf)
	if err != nil {
		t.Error(err)
	}

	actual := path.Join(tmp, innerPathLastToken)
	if !files.Exists(actual) {
		t.Errorf(`No written file %s`, innerPathLastToken)
	}
}

func copyFile(src string, dest string, t *testing.T) error {
	from, err := os.Open(src)
	if err != nil {
		return err
	}
	defer from.Close()

	to, err := os.OpenFile(dest, os.O_RDWR|os.O_CREATE, 0666)
	if err != nil {
		return err
	}
	defer to.Close()

	_, err = io.Copy(to, from)
	if err != nil {
		return err
	}
	return nil
}

func TestWriteArchiveWithSymlinks(t *testing.T) {
	tmp := t.TempDir()
	content := filepath.Join(tmp, "content")
	outside := filepath.Join(tmp, "outside")
	for _, dir := range []string{content, outside} {
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(content, "link")); err != nil {
		t.Skipf("cannot create symbolic links: %v", err)
	}
	added := filepath.Join(tmp, "added.txt")
	if err := os.WriteFile(added, []byte("added"), 0644); err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(tmp, "links.zip")
	if err := zipext.CreateFlat(content, zipPath); err != nil {
		t.Fatal(err)
	}
	// reachable through the link, as a nested archive
	if err := copyFile(zipPath, filepath.Join(outside, "nested.zip"), t); err != nil {
		t.Fatal(err)
	}

	sut := NewZipWriter(NewUI(VerbosityQuiet))
	for _, innerPath := range []string{"link/evil.txt", "link", "link/nested.zip#evil.txt"} {
		err := sut.Write(WriterRequest{FileToAdd: added, InnerPath: innerPath, ZipPath: zipPath, Force: true})
		if err == nil {
			t.Errorf("expected an error writing to %s, got nil", innerPath)
		}
	}
	if files.Exists(filepath.Join(outside, "evil.txt")) {
		t.Error("file written outside the archive")
	}

	if err := sut.Write(WriterRequest{FileToAdd: added, InnerPath: "dir/added.txt", ZipPath: zipPath}); err != nil {
		t.Fatal(err)
	}
	extracted, err := extractToTmp(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(extracted)
	if target, err := os.Readlink(filepath.Join(extracted, "link")); err != nil || target != outside {
		t.Errorf("link not preserved: target %q, error %v", target, err)
	}
	if !files.Exists(filepath.Join(extracted, "dir", "added.txt")) {
		t.Error("file not added")
	}
}
