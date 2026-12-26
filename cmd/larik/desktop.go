package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"larik/internal/desktop"
	"larik/internal/larikdir"
)

func runDesktop(args []string) error {
	if len(args) == 1 && args[0] == "-rex-server" {
		return desktop.Serve()
	}
	if len(args) > 0 {
		switch args[0] {
		case "doctor":
			if len(args) != 1 {
				return fmt.Errorf("usage: larik desktop doctor")
			}
			return desktop.PrintDoctor(os.Stdout)
		case "control":
			return runDesktopControl(args[1:])
		case "phone":
			return runDesktopPhone(args[1:])
		case "remote-ensure":
			// Run over ssh by another machine's Desktop: make sure a
			// session server runs here and say where it listens.
			if err := desktop.EnsureServer(); err != nil {
				return err
			}
			return json.NewEncoder(os.Stdout).Encode(desktop.EnsureInfo(version))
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
			return desktop.OpenDatabase(dir)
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
		fmt.Fprintln(fs.Output(), "Usage: larik desktop [--foreground | --install | --uninstall]\n       larik desktop doctor\n       larik desktop open --database [dir]\n       larik desktop phone pair | list | revoke <id>\n       larik desktop cleanup-classic [--apply [--force-host]]")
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
		if err != nil {
			return err
		}
		fmt.Printf("installed %s, which runs %s\n", where, exe)
		_ = desktop.PrintDoctor(os.Stdout)
		return nil
	}
	if *foreground {
		return desktop.Run()
	}
	logDir := filepath.Join(larikdir.Data(), "logs")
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
		fmt.Println(desktop.ControlHelp())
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
		fmt.Println(desktop.ControlHelp())
		return nil
	}
	if len(args) == 0 {
		return fmt.Errorf("a Desktop control operation is required")
	}
	req := desktop.ControlRequest{Agent: agent}
	if args[0] == "access" && len(args) > 1 && args[1] == "revoke" {
		req.Op = "access.revoke"
		if _, err := desktop.Control(req); err != nil {
			return err
		}
		if err := desktop.RemoveAgentToken(agent); err != nil {
			return err
		}
		fmt.Println(`{"revoked":true}`)
		return nil
	}
	token, err := desktop.AgentToken(agent)
	if err != nil {
		return err
	}
	req.Token = token
	var op string
	paneGiven := false // the ID came as pane <id>, so --pane may not change it
	switch args[0] {
	case "workspace":
		if len(args) < 2 || (args[1] != "list" && args[1] != "focus" && args[1] != "close") {
			return fmt.Errorf("workspace needs list, focus, or close")
		}
		op, args = args[1], args[2:]
	case "events":
		op, args = "events", args[1:]
	case "task":
		var err error
		if op, args, err = parseTaskCommand(&req, args[1:]); err != nil {
			return err
		}
	case "pane":
		if len(args) < 3 {
			return fmt.Errorf("pane needs open <kind> or <id> <action>")
		}
		if args[1] == "open" {
			op, req.Kind, args = "open", args[2], args[3:]
			if !desktop.ControlOpenKindKnown(req.Kind) {
				return fmt.Errorf("unknown pane kind %q", req.Kind)
			}
		} else {
			id, err := strconv.Atoi(args[1])
			if err != nil || id <= 0 {
				return fmt.Errorf("pane needs a positive numeric ID")
			}
			req.Pane, op, args, paneGiven = id, "pane."+args[2], args[3:], true
			// Closing and focusing work on panes of every kind, as
			// workspace close|focus --pane does.
			if op == "pane.close" || op == "pane.focus" {
				op = strings.TrimPrefix(op, "pane.")
			}
		}
	default:
		return fmt.Errorf("unknown Desktop control command %q", args[0])
	}
	if strings.HasPrefix(op, "pane.") {
		if !desktop.ControlActionKnown(strings.TrimPrefix(op, "pane.")) {
			return fmt.Errorf("unknown pane action %q", op)
		}
	}
	req.Op = op
	fs := flag.NewFlagSet("desktop control "+strings.ReplaceAll(op, ".", " "), flag.ContinueOnError)
	fs.IntVar(&req.Tab, "tab", 0, "tab ID for open")
	if (op == "focus" || op == "close") && !paneGiven {
		fs.IntVar(&req.Pane, "pane", 0, "pane ID")
	}
	once := false
	if op == "events" {
		fs.IntVar(&req.Pane, "pane", 0, "events: only those of this pane ID")
		fs.Int64Var(&req.Since, "since", -1, "events: the seq of the last event seen (default: from now)")
		fs.BoolVar(&once, "once", false, "events: print one batch and exit instead of following")
	}
	fs.StringVar(&req.Dir, "dir", "", "directory for open, or for task add (default: this folder)")
	if strings.HasPrefix(op, "task.") {
		fs.StringVar(&req.Title, "title", "", "task add: the task's title")
		fs.StringVar(&req.Role, "role", "", "task add, claim and list: the role's handle, as engineer")
		fs.IntVar(&req.Workspace, "workspace", 0, "task add and list: the workspace's ID, from task workspaces (default for add: the task's own workspace, else the one of the folder)")
	}
	fs.StringVar(&req.URL, "url", "", "browser URL")
	fs.StringVar(&req.Ref, "ref", "", "element ref from a browser snapshot")
	fs.StringVar(&req.Text, "text", "", "terminal or browser input; a task's instructions, summary or review notes")
	fs.BoolVar(&req.Enter, "enter", false, "submit browser input or press Return in terminal")
	fs.StringVar(&req.Profile, "profile", "", "agent-enabled database profile")
	fs.StringVar(&req.Schema, "schema", "", "database schema")
	fs.StringVar(&req.Table, "table", "", "database table")
	fs.StringVar(&req.SQL, "sql", "", "read-only SQL query; draft: SQL for the pane's editor")
	fs.BoolVar(&req.Execute, "execute", false, "draft: also run it in the pane, if it is one read-only query")
	fs.StringVar(&req.Result, "result", "", "results: active, query or data (default active)")
	fs.IntVar(&req.Limit, "limit", 0, "row or terminal line limit")
	fs.StringVar(&req.Path, "path", "", "path within the Files pane root")
	fs.StringVar(&req.Run, "run", "", "terminal: command line to run in a new pane (open terminal --run)")
	fs.StringVar(&req.ReportTo, "report-to", "", "terminal: pane ID, or self, whose agent is told when the new pane's program needs it or ends (open terminal --run)")
	fs.StringVar(&req.Until, "until", "", "wait: comma-separated blocked, done, exit (default blocked,done,exit)")
	fs.IntVar(&req.Timeout, "timeout", 0, "wait: seconds to wait, at most 240 (default 60); results: seconds to wait for a running query")
	fs.BoolVar(&req.New, "new", false, "wait: only count a done or error result reported after the wait began")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if req.Run != "" && (op != "open" || req.Kind != "terminal") {
		return fmt.Errorf("--run only works with: pane open terminal")
	}
	if req.ReportTo != "" {
		if op != "open" || req.Kind != "terminal" || req.Run == "" {
			return fmt.Errorf("--report-to only works with: pane open terminal --run CMD")
		}
		if req.ReportTo == "self" {
			// The terminal this command runs in names its own session.
			if req.Session = os.Getenv("LARIK_DESKTOP_SESSION"); req.Session == "" {
				return fmt.Errorf("--report-to self needs a command run in a Larik Desktop terminal; pass a pane ID instead")
			}
		} else if id, err := strconv.Atoi(req.ReportTo); err != nil || id <= 0 {
			return fmt.Errorf("--report-to needs a pane ID or self")
		}
	}
	if op != "pane.wait" && (req.Until != "" || req.New) || op != "pane.wait" && op != "events" && op != "pane.results" && req.Timeout != 0 {
		return fmt.Errorf("--until, --timeout and --new only work with: pane <id> wait (--timeout also with results and events)")
	}
	if req.Execute && op != "pane.draft" {
		return fmt.Errorf("--execute only works with: pane <id> draft")
	}
	if req.Result != "" && op != "pane.results" {
		return fmt.Errorf("--result only works with: pane <id> results")
	}
	if op == "task.add" && req.Workspace == 0 {
		// An agent's tasks go on the board of its own task.
		if id, err := strconv.Atoi(os.Getenv("LARIK_TASK_WORKSPACE")); err == nil && id > 0 {
			req.Workspace = id
		}
	}
	if strings.HasPrefix(op, "task.") {
		// A task's folder, and the team of the project, are this one's.
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		req.Base = wd
	}
	if op == "open" && req.Dir != "" && !filepath.IsAbs(req.Dir) {
		// The window resolves it: here against this folder, on another
		// machine against the folder of its focused pane.
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		req.Base = wd
	}
	if token == "" {
		token, err := requestDesktopAccess(agent)
		if err != nil {
			return err
		}
		req.Token = token
	}
	if op == "events" {
		return followDesktopEvents(req, once)
	}
	response, err := desktop.Control(req)
	if err != nil {
		return err
	}
	data := response.Data
	if data == nil {
		data = map[string]bool{"ok": true}
	}
	return json.NewEncoder(os.Stdout).Encode(data)
}

// parseTaskCommand reads `task list|workspaces|roles|add|claim`, `task [<id>]
// done|fail` and `task <id> approve|reopen|retry|cancel|remove|list`.
func parseTaskCommand(req *desktop.ControlRequest, args []string) (string, []string, error) {
	const usage = "task needs list, workspaces, roles, add, claim, or <id> done|fail|approve|reopen|retry|cancel|remove"
	if len(args) == 0 {
		return "", nil, fmt.Errorf(usage)
	}
	switch args[0] {
	case "list", "workspaces", "roles", "add", "claim":
		return "task." + args[0], args[1:], nil
	case "done", "fail":
		// The agent of a task knows its own task from its environment.
		id, err := strconv.Atoi(os.Getenv("LARIK_TASK_ID"))
		if err != nil || id <= 0 {
			return "", nil, fmt.Errorf("task %s needs a task ID: task <id> %s", args[0], args[0])
		}
		req.Task, req.Action = id, args[0]
		return "task.do", args[1:], nil
	}
	id, err := strconv.Atoi(args[0])
	if err != nil || id <= 0 || len(args) < 2 {
		return "", nil, fmt.Errorf(usage)
	}
	req.Task = id
	switch action := args[1]; action {
	case "list", "show":
		return "task.list", args[2:], nil
	case "remove":
		return "task.remove", args[2:], nil
	case "done", "fail", "approve", "reopen", "retry", "cancel":
		req.Action = action
		return "task.do", args[2:], nil
	}
	return "", nil, fmt.Errorf(usage)
}

// followDesktopEvents prints Desktop's events, one JSON object a line, as
// they come; with once, the first batch only.
func followDesktopEvents(req desktop.ControlRequest, once bool) error {
	out := json.NewEncoder(os.Stdout)
	for {
		response, err := desktop.Control(req)
		if err != nil {
			return err
		}
		var batch struct {
			Events []json.RawMessage `json:"events"`
			Next   int64             `json:"next"`
		}
		b, err := json.Marshal(response.Data)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &batch); err != nil {
			return err
		}
		for _, e := range batch.Events {
			if err := out.Encode(e); err != nil {
				return err
			}
		}
		if once && (len(batch.Events) > 0 || req.Timeout > 0) {
			return nil
		}
		req.Since = batch.Next
	}
}

// runDesktopPhone pairs, lists and unpairs the phones that may follow
// Desktop's sessions. The pairing code shows on Desktop's screen only.
func runDesktopPhone(args []string) error {
	const usage = "usage: larik desktop phone pair | list | revoke <id>"
	if len(args) == 0 {
		return fmt.Errorf(usage)
	}
	switch {
	case args[0] == "pair" && len(args) == 1:
		if _, err := desktop.Control(desktop.ControlRequest{Op: "phone.pair"}); err != nil {
			return err
		}
		fmt.Println("Larik Desktop shows the address and code to enter on your phone.")
		return nil
	case args[0] == "list" && len(args) == 1:
		resp, err := desktop.Control(desktop.ControlRequest{Op: "phone.list"})
		if err != nil {
			return err
		}
		data, _ := json.Marshal(resp.Data)
		var phones []struct {
			ID, Name         string
			Paired, LastSeen string
		}
		if err := json.Unmarshal(data, &phones); err != nil {
			return err
		}
		if len(phones) == 0 {
			fmt.Println("no paired phones")
		}
		for _, p := range phones {
			seen := p.LastSeen
			if seen == "" {
				seen = "never"
			}
			fmt.Printf("%s\t%s\tpaired %s\tlast seen %s\n", p.ID, p.Name, p.Paired, seen)
		}
		return nil
	case args[0] == "revoke" && len(args) == 2:
		if _, err := desktop.Control(desktop.ControlRequest{Op: "phone.revoke", Phone: args[1]}); err != nil {
			return err
		}
		fmt.Println("unpaired", args[1])
		return nil
	}
	return fmt.Errorf(usage)
}

// requestDesktopAccess asks the person, in the Desktop window, to allow
// agent, and returns its credential. Desktop saves the credential itself
// when they allow it, so a command stopped while it waited (an agent's
// shell gives up after a few minutes) finds it when run again; and a
// request that queued behind the dialog finds it once that is answered.
func requestDesktopAccess(agent string) (string, error) {
	fmt.Fprintf(os.Stderr, "Waiting for you to allow %q in the Larik Desktop window. If this command is stopped first, run it again after allowing.\n", agent)
	grant, err := desktop.Control(desktop.ControlRequest{Op: "access.request", Agent: agent})
	if err != nil {
		if saved, readErr := desktop.AgentToken(agent); readErr == nil && saved != "" {
			return saved, nil
		}
		return "", err
	}
	if grant.Token == "" {
		return "", fmt.Errorf("Desktop did not issue an agent credential")
	}
	if err := desktop.SaveAgentToken(agent, grant.Token); err != nil {
		return "", err
	}
	return grant.Token, nil
}
