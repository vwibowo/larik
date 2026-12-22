package main

import (
	"fmt"
	"os"
	"syscall"

	"larik-rook/internal/session"
	"larik-rook/internal/termproto"
)

// reloadError is what run returns after /reload, once its defers have released the session and stopped the agent.
type reloadError struct{ args []string }

func (e *reloadError) Error() string { return "reload" }

// reloadArgs are the arguments of the program that takes over: the same session (so its provider and model stay),
// read from the saved settings. Plan mode is kept: starting again must never widen what the model may do.
func reloadArgs(s *session.Session, mode string) []string {
	args := sessionArgs(s)
	if mode == "plan" {
		args = append(args, "-mode", "plan")
	}
	return args
}

// execReload replaces this process with a new one. The terminal's resume token goes back into the environment: it
// was taken out at start so nothing larik-rook runs would inherit it.
func execReload(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("reload: cannot find this program (%v); start larik-rook again", err)
	}
	env := os.Environ()
	if resumeToken != "" {
		env = append(env, termproto.TokenEnv+"="+resumeToken)
	}
	if err := syscall.Exec(exe, append([]string{exe}, args...), env); err != nil {
		return fmt.Errorf("reload: %v; start larik-rook again", err)
	}
	return nil
}
