package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync"

	"larik/internal/config"
	"larik/internal/session"
	"larik/internal/trace"
	"larik/internal/traceweb"
)

// traceLevel is the --trace flag: bare --trace means full, --trace=meta|full|off picks a level.
type traceLevel string

func (t *traceLevel) String() string   { return string(*t) }
func (t *traceLevel) IsBoolFlag() bool { return true }
func (t *traceLevel) Set(s string) error {
	switch s {
	case "true":
		s = trace.Full
	case "false":
		s = trace.Off
	}
	if !trace.ValidLevel(s) || s == "" {
		return errors.New("use --trace, or --trace=meta, full or off")
	}
	*t = traceLevel(s)
	return nil
}

var traceFlag traceLevel

// inspector is the trace server the TUI's /trace starts once and keeps until larik exits.
var inspector struct {
	once sync.Once
	srv  *traceweb.Server
	err  error
}

// openTraceInspector serves the traces from inside this larik and opens the browser at the session.
func openTraceInspector(sessionDir string) (string, error) {
	inspector.once.Do(func() {
		srv, err := traceweb.New(config.Home())
		if err != nil {
			inspector.err = err
			return
		}
		ln, err := srv.Listen(0)
		if err != nil {
			inspector.err = err
			return
		}
		go func() { _ = srv.Serve(ln) }()
		inspector.srv = srv
	})
	if inspector.err != nil {
		return "", inspector.err
	}
	u := inspector.srv.URL(filepath.Base(sessionDir))
	_ = openBrowser(u) // without a browser the address is still shown
	return u, nil
}

// traceCmd serves the session traces to a browser on this machine.
func traceCmd(args []string) error {
	fs := flag.NewFlagSet("trace", flag.ContinueOnError)
	port := fs.Int("port", 0, "port on 127.0.0.1 (default: any free port)")
	noOpen := fs.Bool("no-open", false, "print the address instead of opening the browser")
	withStdin := fs.Bool("exit-with-stdin", false, "stop when standard input closes (Larik Desktop's Trace pane)")
	allowHost := fs.String("allow-host", "", "also accept requests naming this IP address (Larik Desktop's proxy to another machine)")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: larik trace [SESSION_ID] [--port N] [--no-open]")
		fmt.Fprintln(fs.Output(), "Serves session traces (recorded with --trace or debug_trace) to your browser, on this machine only.")
		fs.PrintDefaults()
	}
	// Flags may come before or after the session id.
	var id string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if fs.NArg() == 0 {
			break
		}
		if id != "" {
			return fmt.Errorf("unexpected argument %q", fs.Arg(0))
		}
		id, args = fs.Arg(0), fs.Args()[1:]
	}
	home := config.Home()
	if id != "" {
		l, err := findSession(home, id)
		if err != nil {
			return err
		}
		id = filepath.Base(l.Dir)
	} else if wd, err := os.Getwd(); err == nil {
		if r, err := filepath.EvalSymlinks(wd); err == nil {
			wd = r
		}
		for _, l := range session.List(home) { // the newest traced session started here
			if l.Info.Workdir == wd && trace.Exists(l.Dir) {
				id = filepath.Base(l.Dir)
				break
			}
		}
	}
	srv, err := traceweb.New(home)
	if err != nil {
		return err
	}
	if *allowHost != "" {
		if err := srv.AllowHost(*allowHost); err != nil {
			return err
		}
	}
	ln, err := srv.Listen(*port)
	if err != nil {
		return err
	}
	u := srv.URL(id)
	fmt.Fprintln(os.Stderr, "Larik trace inspector (this machine only; Ctrl+C stops it):")
	fmt.Fprintln(os.Stderr, "  "+u)
	if !*noOpen {
		if err := openBrowser(u); err != nil {
			fmt.Fprintln(os.Stderr, "could not open a browser:", err)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	go func() { <-ctx.Done(); ln.Close() }()
	if *withStdin {
		go func() { _, _ = io.Copy(io.Discard, os.Stdin); stop() }()
	}
	if err := srv.Serve(ln); err != nil && ctx.Err() == nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func openBrowser(u string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	return exec.Command(name, u).Start()
}
