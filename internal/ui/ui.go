// Package ui renders the console experience: a single-line spinner that
// always shows what the program is currently doing, and a writer that
// lets log lines and the spinner share one terminal line without
// garbling each other.
//
// The spinner is a process-wide singleton. main installs the real one
// with Use; the pipeline packages announce their current activity
// through Setf and Add. Without an installed spinner all of those calls
// are no-ops, so library code and tests need no setup.
package ui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rivo/uniseg"
	"golang.org/x/term"
)

const (
	// tickInterval is how often the spinner animation advances.
	tickInterval = 100 * time.Millisecond

	// defaultWidth is the assumed terminal width when the real one
	// cannot be determined.
	defaultWidth = 80
)

// frames are the braille dots of the spinner animation.
var frames = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

// erase returns the cursor to the start of the line and clears it.
const erase = "\r\x1b[2K"

// current holds the spinner installed by main; nil until then.
var current atomic.Pointer[Spinner]

// Use installs s as the spinner that the pipeline packages report to.
func Use(s *Spinner) {
	current.Store(s)
}

// Setf announces a new activity on the installed spinner. Without a
// spinner it does nothing.
func Setf(format string, args ...any) {
	if s := current.Load(); s != nil {
		s.Setf(format, args...)
	}
}

// Add counts n finished work items; the running total is appended to the
// status line as "n fertig".
func Add(n int) {
	if s := current.Load(); s != nil {
		s.Add(n)
	}
}

// Writer returns the writer that console output should go through: the
// installed spinner's writer if one is installed, otherwise os.Stderr.
// Routing log output through it keeps the spinner line intact.
func Writer() io.Writer {
	if s := current.Load(); s != nil {
		return s.Writer()
	}
	return os.Stderr
}

// Spinner draws a single status line: a spinning dot followed by the
// current activity. It only renders on a terminal; with a redirected
// writer (pipes, CI) everything stays invisible and the writer is a
// plain pass-through.
type Spinner struct {
	mu       sync.Mutex
	out      io.Writer
	tty      bool
	width    int  // terminal width in cells, for truncating the line
	started  bool // Start was called
	active   bool // spinner currently on the line
	stopped  bool // Stop was called
	frame    int  // animation frame, advanced by the ticker
	activity string
	done     int           // finished work items, shown as "n fertig"
	idle     chan struct{} // closed by Stop to end the render loop
	exited   chan struct{} // closed by the render loop when it returns
}

// New returns a spinner that renders to out, using out's terminal width
// when it is a terminal.
func New(out io.Writer) *Spinner {
	s := &Spinner{out: out, width: defaultWidth}
	if f, ok := out.(*os.File); ok {
		fd := int(f.Fd())
		s.tty = term.IsTerminal(fd)
		if w, _, err := term.GetSize(fd); err == nil && w > 0 {
			s.width = w
		}
	}
	return s
}

// Start begins rendering and shows activity as the first status. Calling
// it more than once is a no-op.
func (s *Spinner) Start(activity string) {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started, s.active = true, true
	s.activity = activity
	s.idle = make(chan struct{})
	s.exited = make(chan struct{})
	s.mu.Unlock()

	go s.loop()
	s.Setf("%s", activity) // render immediately instead of waiting for the first tick
}

// Setf sets the activity text and renders it immediately.
func (s *Spinner) Setf(format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.activity = fmt.Sprintf(format, args...)
	s.render()
}

// Add counts n finished items, shown as "· n fertig" on the status line.
func (s *Spinner) Add(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done += n
	s.render()
}

// Stop ends the spinner and clears its line, so following output starts
// on a clean line. It waits for the render loop to finish, so after Stop
// returns nothing writes to out anymore. It is safe to call more than
// once.
func (s *Spinner) Stop() {
	s.mu.Lock()
	if !s.started || s.stopped {
		s.mu.Unlock()
		return
	}
	s.stopped, s.active = true, false
	close(s.idle)
	exited := s.exited
	s.mu.Unlock()
	<-exited
	if s.tty {
		_, _ = fmt.Fprint(s.out, erase)
	}
}

// Writer returns an io.Writer for log output that cooperates with the
// spinner: it clears the status line before each write and redraws the
// spinner afterwards, so log lines and the spinner can share the
// terminal. On a non-terminal it is a plain pass-through.
func (s *Spinner) Writer() io.Writer {
	return lineWriter{s}
}

// loop advances the animation until Stop is called. It closes exited on
// return, which Stop waits for.
func (s *Spinner) loop() {
	defer close(s.exited)
	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.idle:
			return
		case <-ticker.C:
			s.mu.Lock()
			s.frame++
			s.render()
			s.mu.Unlock()
		}
	}
}

// render redraws the status line. Callers must hold s.mu.
func (s *Spinner) render() {
	if !s.active || !s.tty {
		return
	}
	_, _ = fmt.Fprint(s.out, erase+s.status())
}

// status builds the visible content of the status line, truncated to the
// terminal width so it can never wrap and leave stale characters behind.
// Callers must hold s.mu.
func (s *Spinner) status() string {
	var b strings.Builder
	b.Grow(64)
	b.WriteRune(frames[s.frame%len(frames)])
	b.WriteByte(' ')
	b.WriteString(truncate(s.activity, s.width-4))
	if s.done > 0 {
		fmt.Fprintf(&b, " · %d fertig", s.done)
	}
	return b.String()
}

// lineWriter routes writes around the spinner line.
type lineWriter struct{ s *Spinner }

func (w lineWriter) Write(p []byte) (int, error) {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	live := w.s.active && w.s.tty
	if live {
		_, _ = fmt.Fprint(w.s.out, erase)
	}
	n, err := w.s.out.Write(p)
	// Only redraw after line-complete writes: a partial line is finished
	// by the next write, and redrawing in between would garble it.
	if live && len(p) > 0 && p[len(p)-1] == '\n' {
		w.s.render()
	}
	return n, err
}

// truncate shortens s to at most cells terminal cells, appending an
// ellipsis when it had to cut. Text is measured in display width so
// wide characters (CJK, emoji) cannot push the line into a wrap.
func truncate(s string, cells int) string {
	if cells <= 0 {
		return ""
	}
	if uniseg.StringWidth(s) <= cells {
		return s
	}
	const ellipsis = "…"
	limit := cells - uniseg.StringWidth(ellipsis)
	var b strings.Builder
	for _, r := range s {
		w := uniseg.StringWidth(string(r))
		if w > limit {
			break
		}
		b.WriteRune(r)
		limit -= w
	}
	b.WriteString(ellipsis)
	return b.String()
}
