package zipext

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"io"
	"os"
	"runtime"
	"sync"
)

const (
	// Files up to this size are read and compressed in memory, several at a time.
	maxInMemory = 1 << 20
	// The same level used by archive/zip.
	compressionLevel = 5
	maxCompressors   = 8
)

// entry is a file, a directory or a symbolic link to be added to a zip.
type entry struct {
	header *zip.FileHeader
	// path is the file to read, empty if content is already set.
	path string
	// inMemory tells that a compressor sets content and compressed, or err, and then closes ready.
	inMemory   bool
	ready      chan struct{}
	content    []byte
	compressed []byte
	err        error
}

// pipeline adds entries to a zip in the order they are received, compressing small files in parallel.
type pipeline struct {
	ctx      context.Context
	cancel   context.CancelCauseFunc
	zw       *zip.Writer
	current  *entry
	jobs     chan *entry
	ordered  chan *entry
	finished sync.WaitGroup
}

func newPipeline(parent context.Context, zw *zip.Writer) *pipeline {
	workers := min(runtime.GOMAXPROCS(0), maxCompressors)
	p := &pipeline{
		zw:      zw,
		jobs:    make(chan *entry, workers),
		ordered: make(chan *entry, 2*workers),
	}
	p.ctx, p.cancel = context.WithCancelCause(parent)
	zw.RegisterCompressor(zip.Deflate, p.compressor)
	for i := 0; i < workers; i++ {
		p.finished.Add(1)
		go p.compressAll()
	}
	p.finished.Add(1)
	go p.writeAll()
	return p
}

// add queues an entry. An error means that the zip has already failed.
func (p *pipeline) add(e *entry) error {
	if e.inMemory {
		e.ready = make(chan struct{})
	}
	select {
	case <-p.ctx.Done():
		return context.Cause(p.ctx)
	case p.ordered <- e:
	}
	if e.inMemory {
		// Never blocks forever: compressors consume the queue also after a failure.
		p.jobs <- e
	}
	return nil
}

// close waits for the queued entries to be written. If err is not nil they are discarded.
func (p *pipeline) close(err error) error {
	if err != nil {
		p.cancel(err)
	}
	close(p.jobs)
	close(p.ordered)
	p.finished.Wait()
	err = context.Cause(p.ctx)
	p.cancel(nil)
	return err
}

func (p *pipeline) compressAll() {
	defer p.finished.Done()
	// The error is only for invalid levels.
	fw, _ := flate.NewWriter(io.Discard, compressionLevel)
	for e := range p.jobs {
		if p.ctx.Err() == nil {
			e.err = e.compress(fw)
		}
		close(e.ready)
	}
}

func (e *entry) compress(fw *flate.Writer) error {
	content, err := os.ReadFile(e.path)
	if err != nil {
		return err
	}
	var compressed bytes.Buffer
	fw.Reset(&compressed)
	if _, err := fw.Write(content); err != nil {
		return err
	}
	if err := fw.Close(); err != nil {
		return err
	}
	e.content, e.compressed = content, compressed.Bytes()
	return nil
}

func (p *pipeline) writeAll() {
	defer p.finished.Done()
	for e := range p.ordered {
		if p.ctx.Err() != nil {
			continue
		}
		if err := p.write(e); err != nil {
			p.cancel(err)
		}
	}
}

func (p *pipeline) write(e *entry) error {
	if e.inMemory {
		<-e.ready
		if e.err != nil {
			return e.err
		}
	}
	p.current = e
	w, err := p.zw.CreateHeader(e.header)
	if err != nil {
		return err
	}
	if e.path == "" || e.inMemory {
		if len(e.content) > 0 {
			_, err = w.Write(e.content)
		}
		return err
	}
	f, err := os.Open(e.path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(w, &cancelableReader{p.ctx, f})
	return err
}

// compressor is called by the zip writer for the current entry, and uses the data already compressed, if any.
func (p *pipeline) compressor(w io.Writer) (io.WriteCloser, error) {
	if p.current.inMemory {
		return &precompressed{w, p.current.compressed}, nil
	}
	return flate.NewWriter(w, compressionLevel)
}

// precompressed ignores the content it receives, which the zip writer needs for the checksum,
// and writes its compressed form.
type precompressed struct {
	w          io.Writer
	compressed []byte
}

func (c *precompressed) Write(b []byte) (int, error) {
	return len(b), nil
}

func (c *precompressed) Close() error {
	_, err := c.w.Write(c.compressed)
	return err
}

// cancelableReader fails once the context is canceled.
type cancelableReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *cancelableReader) Read(b []byte) (int, error) {
	if c.ctx.Err() != nil {
		return 0, context.Cause(c.ctx)
	}
	return c.r.Read(b)
}
