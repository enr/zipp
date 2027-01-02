# zipp

![CI Linux Mac](https://github.com/enr/zipp/workflows/CI%20Linux%20Mac/badge.svg)
![CI Windows](https://github.com/enr/zipp/workflows/CI%20Windows/badge.svg)
[![Documentation](https://img.shields.io/badge/Website-Documentation-orange)](https://enr.github.io/zipp/)
[![Download](https://img.shields.io/badge/Download-Last%20release-brightgreen)](https://github.com/enr/zipp/releases/latest)


Zip utilities:

- `zipls`: lists zip contents
- `zipts`: creates a zip file with a timestamp suffix in the name
- `zipw`: add file to existing zip

The same features can be used from Go code: see [Go library](#go-library).

![screenshot](Screenshot.jpg "Zipp screenshot")

## Shell completion

Every command prints its own completion script for bash, zsh and fish, with the options of the installed version.

For bash, add to `~/.bashrc`:

```bash
for c in zipls zipts zipw; do eval "$($c --completion bash)"; done
```

For zsh, add to `~/.zshrc`, after `compinit`:

```bash
for c in zipls zipts zipw; do eval "$($c --completion zsh)"; done
```

For fish, add to `~/.config/fish/config.fish`:

```bash
for c in zipls zipts zipw; $c --completion fish | source; end
```

## Go library

The code behind the commands is also available as a Go library, in the package `zipext`.
It requires the Go version declared in `go.mod` or later.

```bash
go get github.com/enr/zipp/lib/zipext@latest
```

```go
package main

import (
	"archive/zip"
	"fmt"
	"log"

	"github.com/enr/zipp/lib/zipext"
)

func main() {
	// Create an archive containing the directory "project".
	// The directory of the archive must already exist.
	if err := zipext.Create("project", "project.zip"); err != nil {
		log.Fatal(err)
	}

	// Visit the archive contents.
	err := zipext.Walk("project.zip", func(f *zip.File, err error) error {
		if err != nil {
			return err
		}
		fmt.Println(f.Name)
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}

	// Extract the archive. Files that already exist are not overwritten.
	if err := zipext.Extract("project.zip", "extracted"); err != nil {
		log.Fatal(err)
	}
}
```

| Function | Description |
|----------|-------------|
| `Create(input, zip)` | Creates an archive; if `input` is a directory, the archive contains the directory itself |
| `CreateFlat(input, zip)` | Like `Create`, but the archive contains only the contents of the directory |
| `CreateExcluding(input, zip, exclusions)` | Like `Create`, skipping files whose path in the archive matches one of the regular expressions, such as `\.log$`; an invalid expression is an error |
| `CreateWithOptions(input, zip, options)` | Like `Create`, with the choices in `Options`: `Flat`, `Exclusions`, `FollowSymlinks`, `Files` to add only the listed files, `NoOverwrite`, `Context` to stop the creation, `Added`, `Skipped` and `Repeated` to know what is archived |
| `Extract(zip, dir)` | Extracts an archive into `dir`, creating it if its parent exists; permissions and dates are restored |
| `Walk(zip, fn)` | Calls `fn` for each entry of the archive |
| `IsValidZip(file)` | Reports whether the content of the file is detected as zip, including jar, war and ear files |

Symbolic links inside `input` are stored as links, and `Extract` restores them; the files they lead to are not read.
To archive those files in place of the links, set `FollowSymlinks`, but only for directories you trust: a link could add private files, such as those in `~/.ssh`, to the archive.
Pipes, sockets and devices are left out: use `Skipped` to know about them.
`Extract` never writes outside `dir`, but a restored link can lead outside of it: take care when reading files extracted from archives you do not trust.
On Windows, extracting links can require the developer mode or administrator rights.

### Moving from `github.com/enr/zipext`

The library was previously published as `github.com/enr/zipext`, up to version 0.5.0.
The functions are the same: replace the import path with `github.com/enr/zipp/lib/zipext`.
The library is now released together with the commands and follows the zipp version numbers.

## License

Apache 2.0 - see LICENSE file.

Copyright 2014-TODAY zipp contributors
