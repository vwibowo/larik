package desktop

import (
	"bufio"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"larik/internal/desktop/rex"
)

// localMachine is the id of the machine the app runs on.
const localMachine = "local"

// machine is a computer whose session server the window can show: this
// one, or another reached by ssh.
type machine struct {
	// ID is "local", "ssh:<host>" for a host of ~/.ssh/config or
	// "manual:<target>" for one the user added.
	ID string `json:"id"`
	// Name is what the picker calls it; Target is the ssh destination,
	// a host of ~/.ssh/config or user@host.
	Name   string `json:"name"`
	Target string `json:"target"`
	// LarikPath is the path of larik there, "larik" when empty.
	LarikPath string `json:"larikPath,omitempty"`
	Manual    bool   `json:"-"`
}

func (m machine) remote() bool { return m.ID != localMachine }

// validTarget tells an ssh destination that is safe to hand to ssh as
// one: no options, no spaces.
func validTarget(t string) bool {
	return t != "" && !strings.HasPrefix(t, "-") && !strings.ContainsAny(t, " \t\r\n'\"\\;|&$`")
}

func validLarikPath(p string) bool { return rex.ValidLarikPath(p) }

func validMachines(in []machine) []machine {
	var out []machine
	seen := map[string]bool{}
	for _, m := range in {
		m.Target = strings.TrimSpace(m.Target)
		if !validTarget(m.Target) || seen[m.Target] {
			continue
		}
		seen[m.Target] = true
		m.ID, m.Manual = "manual:"+m.Target, true
		if m.LarikPath != "" && !validLarikPath(m.LarikPath) {
			m.LarikPath = ""
		}
		if strings.TrimSpace(m.Name) == "" {
			m.Name = m.Target
		}
		out = append(out, m)
	}
	return out
}

// machines lists the window's machines: this one, then those the user
// added, then the hosts of ~/.ssh/config not hidden nor added.
func (a *App) machines() []machine {
	list := []machine{{ID: localMachine, Name: thisMachine()}}
	added := map[string]bool{}
	for _, m := range prefs.Machines {
		m.Manual = true
		list = append(list, m)
		added[m.Target] = true
	}
	home, _ := os.UserHomeDir()
	for _, h := range sshConfigHosts(filepath.Join(home, ".ssh", "config")) {
		if added[h] || slices.Contains(prefs.HiddenHosts, h) {
			continue
		}
		list = append(list, machine{ID: "ssh:" + h, Name: h, Target: h})
	}
	return list
}

// machineByID finds a machine of the list, or one a connection still has.
func (a *App) machineByID(id string) (machine, bool) {
	for _, m := range a.machines() {
		if m.ID == id {
			return m, true
		}
	}
	if h := a.hosts[id]; h != nil {
		return h.m, true
	}
	return machine{}, false
}

// gitHosts are hosts of ~/.ssh/config that serve git, not shells.
var gitHosts = map[string]bool{"github.com": true, "gitlab.com": true, "bitbucket.org": true, "ssh.dev.azure.com": true, "codeberg.org": true}

// sshConfigHosts lists the concrete hosts of an ssh config file and of the
// files it includes: patterns are left out, as they name no one machine.
func sshConfigHosts(path string) []string {
	var hosts []string
	seen := map[string]bool{}
	var read func(path string, depth int)
	read = func(path string, depth int) {
		f, err := os.Open(path)
		if err != nil {
			return
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			key, rest, _ := strings.Cut(strings.Replace(line, "=", " ", 1), " ")
			fields := strings.Fields(rest)
			switch strings.ToLower(key) {
			case "host":
				for _, h := range fields {
					h = strings.Trim(h, `"`)
					if h == "" || strings.ContainsAny(h, "*?!") || gitHosts[strings.ToLower(h)] || seen[h] || !validTarget(h) {
						continue
					}
					seen[h] = true
					hosts = append(hosts, h)
				}
			case "include":
				if depth > 0 {
					continue
				}
				for _, pat := range fields {
					pat = strings.Trim(pat, `"`)
					if strings.HasPrefix(pat, "~/") {
						home, _ := os.UserHomeDir()
						pat = filepath.Join(home, pat[2:])
					} else if !filepath.IsAbs(pat) {
						pat = filepath.Join(filepath.Dir(path), pat)
					}
					matches, _ := filepath.Glob(pat)
					for _, m := range matches {
						read(m, depth+1)
					}
				}
			}
		}
	}
	read(path, 0)
	return hosts
}
