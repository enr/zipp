package core

import (
	"fmt"
	"os"
	"time"
)

// StartSpinner displays a spinning indicator to stderr while work is being done.
// It suppresses itself when stderr is not a TTY (e.g. pipes, CI).
// Returns a stop function that clears the spinner line, and can be called more than once.
func StartSpinner(msg string) func() {
	if !isTerminal(os.Stderr) {
		return func() {}
	}
	frames := []string{"|", "/", "-", "\\"}
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(80 * time.Millisecond)
		defer ticker.Stop()
		for i := 0; ; i++ {
			fmt.Fprintf(os.Stderr, "\r  %s  %s", frames[i%len(frames)], msg)
			select {
			case <-done:
				return
			case <-ticker.C:
			}
		}
	}()
	running := true
	return func() {
		if !running {
			return
		}
		running = false
		close(done)
		<-stopped
		fmt.Fprintf(os.Stderr, "\r\033[K")
	}
}
