---
title: zipp
description: Command-line zip utilities — list, timestamp and update zip archives.
---

## Usage

Zip utilities:

- `zipls`: lists zip contents
- `zipts`: creates a zip file with a timestamp suffix in the name
- `zipw`: add file to existing zip

## Zipw

Add file to zip.

Add the file `README.md` to the zip `dist/zipp-0.7.0-dev_linux_amd64.zip` in the path `zipp-0.7.0-dev_linux_amd64/myreadme.md`:

```bash
$ zipw -f README.md -i 'zipp-0.7.0-dev_linux_amd64/myreadme.md' -z dist/zipp-0.7.0-dev_linux_amd64.zip
$ zipls dist/zipp-0.7.0-dev_linux_amd64.zip
zipp-0.7.0-dev_linux_amd64/myreadme.md
zipp-0.7.0-dev_linux_amd64/zipls
zipp-0.7.0-dev_linux_amd64/zipw
zipp-0.7.0-dev_linux_amd64/zipts
```

Nested write is supported.

Add the file `README.md` in the path `com/example/readme.md` into the file `WEB-INF/lib/library.jar` into the file `webapp.war` into the file `corporate.ear`:

```bash
$ zipw -f README.md -i 'webapp.war#WEB-INF/lib/library.jar#com/example/readme.md' -z corporate.ear
```

Parameters can also be passed via a YAML file:

```bash
$ zipw -p zipw.yml
```

The other entries are copied as they are, with their permissions, dates, order and compression, and the archive is replaced only when the new one is complete.

In the YAML file, `inner` is optional; options given on the command line prevail over the file:

```yaml
file: README.md
zip: app.zip
inner: docs/readme.md
```

Without `-i`, the path in the archive is the path of the file, without the leading `/` or `../`. If the inner path ends with `/`, or is a directory of the archive, the file is added to that directory.

Symbolic links in the archive are preserved. `zipw` does not write through them: if the inner path crosses a link, it reports an error.

If neither `-f` nor `-p` is provided, `zipw` enters interactive mode and prompts for the parameters.

Preview what would happen without modifying any file:

```bash
$ zipw -f README.md -i 'archive/readme.md' -z app.zip --dry-run
```

Available flags:

| Flag | Description |
|------|-------------|
| `-f, --file`     | File to add to the archive |
| `-z, --zip`      | Zip archive to update |
| `-i, --inner`    | Inner path inside the archive (defaults to the source file path; ending with `/` adds the file to that directory) |
| `-p, --params`   | YAML file containing parameters: `file`, `zip`, `inner` |
| `-N, --dry-run`  | Print what would happen without modifying any file |
| `--force`        | Overwrite existing entries without prompting |
| `--no-overwrite` | Abort with an error if the entry already exists |
| `-q, --quiet`    | Quiet mode |
| `-V, --verbose`  | Verbose mode |
| `--completion` | Print the completion script for a shell: `bash`, `zsh` or `fish` |

## Zipls

List contents of a zip file.

```bash
$ zipls dist/zipp-0.7.0-dev_linux_amd64.zip
NAME                                  TYPE
--------------------------------------
zipp-0.7.0-dev_linux_amd64/          dir
zipp-0.7.0-dev_linux_amd64/zipls     file
zipp-0.7.0-dev_linux_amd64/zipw      file
zipp-0.7.0-dev_linux_amd64/zipts     file
```

Show file sizes and modification times:

```bash
$ zipls -s -t dist/zipp-0.7.0-dev_linux_amd64.zip
```

Filter entries by pattern (highlighted in output):

```bash
$ zipls --grep zipw dist/zipp-0.7.0-dev_linux_amd64.zip
```

Exclude entries matching a pattern:

```bash
$ zipls --exclude test dist/zipp-0.7.0-dev_linux_amd64.zip
```

Sort results:

```bash
$ zipls --sort size dist/zipp-0.7.0-dev_linux_amd64.zip
$ zipls --sort date --reverse dist/zipp-0.7.0-dev_linux_amd64.zip
```

Print only the names, one per line, for use in scripts:

```bash
$ zipls --names dist/zipp-0.7.0-dev_linux_amd64.zip | grep readme
```

Or print every detail as JSON, an array of objects, or as CSV, with a header:

```bash
$ zipls --format json app.zip | jq -r '.[] | select(.size > 1000000) | .name'
$ zipls --format csv app.zip > app.csv
```

Both have the fields `name`, `type` (`file`, `dir` or `link`), `size` in bytes, `size_human`, `is_dir`, `modified` and, for links, `target`.

Symbolic links are shown with their target, as `name -> target`. In the table, control characters in names are escaped.

Available flags:

| Flag | Description |
|------|-------------|
| `-g, --grep`    | Filter entries containing pattern (highlighted in output) |
| `-e, --exclude` | Exclude entries containing pattern |
| `-d, --dir`     | Show only directories |
| `-s, --size`    | Show file size |
| `-t, --time`    | Show modification time |
| `-n, --names`   | Print only the names, one per line, for use in scripts |
| `-f, --format`  | Output format: `text` (default), `json`, `csv` |
| `--sort`        | Sort order: `none` (default), `name`, `size`, `date` |
| `-r, --reverse` | Reverse sort order |
| `--completion` | Print the completion script for a shell: `bash`, `zsh` or `fish` |

## Zipts

Create a zip file with timestamp suffix:

```bash
$ zipts testdata/
Zipping  /home/enrico/Projects/zipp/testdata
Completed /home/enrico/Projects/zipp/testdata-20210227173843.zip (12 entries, 34.5 kB)
```

It is possible to exclude files from zip:

```bash
$ zipts -x '\.git/' -x '\.log$' .
```

Exclusions are regular expressions, not shell patterns such as `*.log`: if one is not valid, `zipts` reports an error and does not create the archive. A directory whose path followed by `/` matches, as with `-x 'node_modules/'`, is skipped without reading it.

Pipes, sockets and devices can not be archived: they are skipped with a warning.

Symbolic links inside the directory are stored as links: the files they lead to are not added to the archive, so a link leading outside the directory does not work on another computer.

To archive the files in place of the links, use `-L`:

```bash
$ zipts -L .
```

Use `-L` only on directories you trust: a link can lead anywhere, for example to `~/.ssh`, and those files would end up in the archive. With `-L`, broken links, and links leading back to a directory that contains them, are skipped. A directory reached through several links is archived once for each of them: when directories link to each other the archive can become much larger than the input, and `zipts` shows a warning.

To leave a link out, exclude it: `-x 'path/to/link$'`.

To archive only the files tracked by Git, leaving out `.git`, ignored files and anything else, use `-g`:

```bash
$ zipts -g .
```

It requires the `git` command, and works also on a directory inside a repository. The files are those on disk, including changes not committed yet; for the last commit, use `git archive`. New files are left out until you run `git add`: `zipts` warns about them, and `-V` lists them. Files of submodules are included, if downloaded. The other options still apply: `-x` leaves out some of the tracked files and, with `-L`, a tracked link to a directory adds everything in it, tracked or not. Outside a repository, `zipts` reports an error and does not create the archive.

Write the archive to a specific output directory:

```bash
$ zipts -o /tmp/backups .
```

Without `-o` the archive is created in the current directory. The exception is when that is the directory to zip, as in `zipts .`: the archive goes next to it, so that the next one does not include it. The same happens, with a warning, if `-o` is the directory to zip.

If `-o` is a directory inside the one to zip, the archives already there are added to the new one. To leave them out, exclude them: `zipts -o backups -x '/backups/' .`

An existing archive is never overwritten: if there is already one with the same timestamp, the name of the new one ends with `-2`.

Preview the output path without creating the archive:

```bash
$ zipts -N .
```

Use it in a script: with `-p` the only thing written to stdout is the absolute path of the archive.
Errors go to stderr and the exit code is non-zero, in which case stdout is empty:

```bash
archive=$(zipts -p -o /tmp/backups .) || exit 1
scp "$archive" backup@example.com:
```

With `-N -p` the path is printed without creating the archive.
Flags can be before or after the input path. To zip a path starting with `-`, write `--` before it.

Available flags:

| Flag | Description |
|------|-------------|
| `-x, --exclude` | Exclude files matching regular expression (repeatable) |
| `-L, --follow-links` | Archive the files symbolic links lead to, even outside the input directory, instead of the links |
| `-g, --git-tracked` | Archive only the files tracked by Git, as they are on disk |
| `-o, --out`     | Output directory (defaults to the current one, or to its parent if the input is the current one) |
| `-N, --noop`    | Print output path without creating the archive |
| `-p, --print`   | Print only the absolute path of the archive to stdout, for use in scripts |
| `-q, --quiet`   | Quiet mode |
| `-V, --verbose` | Verbose mode |
| `--completion` | Print the completion script for a shell: `bash`, `zsh` or `fish` |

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

## License

[Apache License 2.0](https://www.apache.org/licenses/LICENSE-2.0) — Copyright (C) 2016-TODAY zipp contributors.
