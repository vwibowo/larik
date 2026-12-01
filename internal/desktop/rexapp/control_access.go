package rexapp

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/egoist/mygo"

	"larik/internal/desktop/rexapp/internal/rex"
)

var agentNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

func validateAgentName(name string) error {
	if !agentNamePattern.MatchString(name) {
		return errors.New("agent name must use lowercase letters, digits, and hyphens")
	}
	return nil
}

func agentTokenPath(name string) string {
	return filepath.Join(rex.Dir(), "agent-access", name+".json")
}

// AgentToken reads the CLI credential for one named agent integration.
func AgentToken(name string) (string, error) {
	if err := validateAgentName(name); err != nil {
		return "", err
	}
	b, err := os.ReadFile(agentTokenPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var entry struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(b, &entry); err != nil {
		return "", err
	}
	return entry.Token, nil
}

// SaveAgentToken stores a granted credential outside command arguments.
func SaveAgentToken(name, token string) error {
	if err := validateAgentName(name); err != nil {
		return err
	}
	b, _ := json.Marshal(struct {
		Token string `json:"token"`
	}{token})
	return writePrivateFile(agentTokenPath(name), b)
}

// RemoveAgentToken drops the local credential after Desktop revokes it.
func RemoveAgentToken(name string) error {
	if err := validateAgentName(name); err != nil {
		return err
	}
	err := os.Remove(agentTokenPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func grantsPath() string { return filepath.Join(rex.Dir(), "agent-grants.json") }

func readGrants() (map[string]string, error) {
	grants := map[string]string{}
	b, err := os.ReadFile(grantsPath())
	if errors.Is(err, os.ErrNotExist) {
		return grants, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &grants); err != nil {
		return nil, err
	}
	return grants, nil
}

func writeGrants(grants map[string]string) error {
	b, err := json.Marshal(grants)
	if err != nil {
		return err
	}
	return writePrivateFile(grantsPath(), b)
}

func writePrivateFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".larik-access-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func tokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (a *App) authorizeControl(request controlRequest) (string, error) {
	if err := validateAgentName(request.Agent); err != nil {
		return "", err
	}
	grants, err := readGrants()
	if err != nil {
		return "", err
	}
	if stored := grants[request.Agent]; stored != "" {
		if request.Token == "" || subtle.ConstantTimeCompare([]byte(stored), []byte(tokenDigest(request.Token))) != 1 {
			return "", errors.New("Desktop agent grant is missing or revoked; remove the old local credential and request access again")
		}
		return "", nil
	}
	if request.Token != "" {
		return "", errors.New("Desktop agent grant was revoked; remove the old local credential and request access again")
	}
	if a.win == nil {
		return "", errors.New("Desktop grant requires an open window")
	}
	result, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent: a.win, Title: "Allow agent access to Larik Desktop?",
		Message: fmt.Sprintf("Allow %q to control Desktop panes? Browser pages, terminal input, Files previews, and agent-enabled database connections may be accessible. You can revoke this grant later.", request.Agent),
		Buttons: []string{"Deny", "Allow"}, DefaultButton: 0, CancelButton: 0,
	})
	if err != nil || result.Button != 1 {
		return "", errors.New("Desktop agent access denied")
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(secret[:])
	grants[request.Agent] = tokenDigest(token)
	if err := writeGrants(grants); err != nil {
		return "", err
	}
	return token, nil
}

func revokeGrant(name string) error {
	if err := validateAgentName(name); err != nil {
		return err
	}
	grants, err := readGrants()
	if err != nil {
		return err
	}
	delete(grants, name)
	return writeGrants(grants)
}
