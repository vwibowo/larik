package desktop

import (
	"time"

	"larik/internal/session"
	sessionstatus "larik/internal/status"
)

// resumableAgentSessions finds the last Larik conversation opened in each
// Desktop terminal. A normal exit releases its status file; a machine restart
// leaves the PID set, so only an interrupted conversation is reopened.
type agentResume struct {
	ID  string
	Dir string
}

func resumableAgentSessions(dataDir string) map[string]agentResume {
	projects, err := session.Index(dataDir, session.IndexOptions{Scratch: true})
	if err != nil {
		return nil
	}
	type candidate struct {
		agent       agentResume
		updated     time.Time
		interrupted bool
	}
	latest := map[string]candidate{}
	for _, project := range projects {
		for _, info := range project.Sessions {
			file, ok := sessionstatus.Read(info.Path)
			if !ok || file.DesktopSession == "" || file.FrontEnd != "tui" {
				continue
			}
			if prior, ok := latest[file.DesktopSession]; ok && !file.Updated.After(prior.updated) {
				continue
			}
			latest[file.DesktopSession] = candidate{
				agent: agentResume{ID: info.ID, Dir: info.Cwd}, updated: file.Updated,
				interrupted: file.PID > 0 && !file.Running(),
			}
		}
	}
	out := map[string]agentResume{}
	for terminal, c := range latest {
		if c.interrupted {
			out[terminal] = c.agent
		}
	}
	return out
}
