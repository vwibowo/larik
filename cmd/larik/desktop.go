package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"larik/internal/config"
	"larik/internal/desktop"
	"larik/internal/desktop/rexapp"
)

func runDesktop(args []string) error {
	if len(args) == 1 && args[0] == "-rex-server" {
		return rexapp.Serve()
	}
	if len(args) > 0 {
		switch args[0] {
		case "control":
			return runDesktopControl(args[1:])
		case "hook":
			return nil // Existing installed hooks may still call this.
		case "open":
			fs := flag.NewFlagSet("desktop open", flag.ContinueOnError)
			database := fs.Bool("database", false, "open a Database pane")
			if err := fs.Parse(args[1:]); err != nil {
				return err
			}
			if !*database || fs.NArg() > 1 {
				return fmt.Errorf("usage: larik desktop open --database [dir]")
			}
			dir := "."
			if fs.NArg() == 1 {
				dir = fs.Arg(0)
			}
			return rexapp.OpenDatabase(dir)
		case "cleanup-classic":
			fs := flag.NewFlagSet("desktop cleanup-classic", flag.ContinueOnError)
			apply := fs.Bool("apply", false, "remove verified classic integrations")
			force := fs.Bool("force-host", false, "stop an active classic host")
			if err := fs.Parse(args[1:]); err != nil {
				return err
			}
			if fs.NArg() != 0 || (*force && !*apply) {
				return fmt.Errorf("usage: larik desktop cleanup-classic [--apply [--force-host]]")
			}
			return desktop.CleanupClassic(os.Stdout, *apply, *force)
		}
	}
	fs := flag.NewFlagSet("desktop", flag.ContinueOnError)
	foreground := fs.Bool("foreground", false, "keep the window attached to this terminal")
	install := fs.Bool("install", false, "install the Larik Desktop launcher")
	uninstall := fs.Bool("uninstall", false, "remove the Larik Desktop launcher")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: larik desktop [--foreground | --install | --uninstall]\n       larik desktop open --database [dir]\n       larik desktop cleanup-classic [--apply [--force-host]]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected desktop argument %q", fs.Arg(0))
	}
	if (*install && (*uninstall || *foreground)) || (*uninstall && *foreground) {
		return fmt.Errorf("choose one desktop option")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if *uninstall {
		removed, err := desktop.Uninstall()
		for _, p := range removed {
			fmt.Println("removed", p)
		}
		if err == nil && len(removed) == 0 {
			fmt.Println("nothing to remove")
		}
		return err
	}
	if *install {
		where, err := desktop.Install(exe)
		if err == nil {
			fmt.Printf("installed %s, which runs %s\n", where, exe)
		}
		return err
	}
	if *foreground {
		return rexapp.Run()
	}
	logDir := filepath.Join(config.DataDir(), "logs")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return err
	}
	logPath := filepath.Join(logDir, "desktop.log")
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(exe, "desktop", "--foreground")
	cmd.Stdout, cmd.Stderr = log, log
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	fmt.Printf("larik desktop is open (log: %s)\n", logPath)
	return cmd.Process.Release()
}

// runDesktopControl is a harness-neutral JSON CLI. Credentials are loaded
// from an owner-only file, never accepted on the command line.
func runDesktopControl(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println("Usage: larik desktop control [--agent name] list|open|focus|close|terminal read|terminal send|browser navigate|browser snapshot|browser click|browser type|database profiles|database schema|database rows|database query|files list|files preview|access revoke [flags]")
		return nil
	}
	agent := "larik"
	if args[0] == "--agent" {
		if len(args) < 3 {
			return fmt.Errorf("--agent needs a name and operation")
		}
		agent, args = args[1], args[2:]
	}
	if args[0] == "-h" || args[0] == "--help" {
		fmt.Println("Usage: larik desktop control [--agent name] list|open|focus|close|terminal read|terminal send|browser navigate|browser snapshot|browser click|browser type|database profiles|database schema|database rows|database query|files list|files preview|access revoke [flags]")
		return nil
	}
	if len(args) == 0 {
		return fmt.Errorf("a Desktop control operation is required")
	}
	req := rexapp.ControlRequest{Agent: agent}
	if args[0] == "access" && len(args) > 1 && args[1] == "revoke" {
		req.Op = "access.revoke"
		if _, err := rexapp.Control(req); err != nil {
			return err
		}
		if err := rexapp.RemoveAgentToken(agent); err != nil {
			return err
		}
		fmt.Println(`{"revoked":true}`)
		return nil
	}
	token, err := rexapp.AgentToken(agent)
	if err != nil {
		return err
	}
	req.Token = token
	op := args[0]
	if op == "terminal" || op == "browser" || op == "database" || op == "files" {
		if len(args) < 2 {
			return fmt.Errorf("%s needs an operation", op)
		}
		op += "." + args[1]
		args = args[2:]
	} else {
		args = args[1:]
	}
	allowed := map[string]bool{"list": true, "open": true, "focus": true, "close": true,
		"terminal.read": true, "terminal.send": true, "browser.navigate": true, "browser.snapshot": true,
		"browser.click": true, "browser.type": true, "database.profiles": true, "database.schema": true,
		"database.rows": true, "database.query": true, "files.list": true, "files.preview": true}
	if !allowed[op] {
		return fmt.Errorf("unknown Desktop control operation %q", op)
	}
	req.Op = op
	fs := flag.NewFlagSet("desktop control "+strings.ReplaceAll(op, ".", " "), flag.ContinueOnError)
	fs.StringVar(&req.Kind, "kind", "", "pane kind for open")
	fs.IntVar(&req.Tab, "tab", 0, "tab ID for open")
	fs.IntVar(&req.Pane, "pane", 0, "pane ID")
	fs.StringVar(&req.Dir, "dir", "", "directory for open")
	fs.StringVar(&req.URL, "url", "", "browser URL")
	fs.StringVar(&req.Ref, "ref", "", "element ref from a browser snapshot")
	fs.StringVar(&req.Text, "text", "", "terminal or browser input")
	fs.BoolVar(&req.Enter, "enter", false, "submit browser input or press Return in terminal")
	fs.StringVar(&req.Profile, "profile", "", "agent-enabled database profile")
	fs.StringVar(&req.Schema, "schema", "", "database schema")
	fs.StringVar(&req.Table, "table", "", "database table")
	fs.StringVar(&req.SQL, "sql", "", "read-only SQL query")
	fs.IntVar(&req.Limit, "limit", 0, "row or terminal line limit")
	fs.StringVar(&req.Path, "path", "", "path within the Files pane root")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if op == "open" && req.Dir != "" {
		abs, err := filepath.Abs(req.Dir)
		if err != nil {
			return err
		}
		req.Dir = abs
	}
	if token == "" {
		grant, err := rexapp.Control(rexapp.ControlRequest{Op: "access.request", Agent: agent})
		if err != nil {
			return err
		}
		if grant.Token == "" {
			return fmt.Errorf("Desktop did not issue an agent credential")
		}
		if err := rexapp.SaveAgentToken(agent, grant.Token); err != nil {
			return err
		}
		req.Token = grant.Token
	}
	response, err := rexapp.Control(req)
	if err != nil {
		return err
	}
	data := response.Data
	if data == nil {
		data = map[string]bool{"ok": true}
	}
	return json.NewEncoder(os.Stdout).Encode(data)
}
