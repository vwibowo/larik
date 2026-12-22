package main

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"

	"larik-rook/internal/auth"
	"larik-rook/internal/config"
	"larik-rook/internal/configui"
)

func configOptions(home, workdir string) configui.Options {
	store := &auth.Store{Root: home}
	return configui.Options{Home: home, Workdir: workdir,
		Login: func(ctx context.Context, notify func(string)) error {
			opener := func(url string) error {
				program := "xdg-open"
				if runtime.GOOS == "darwin" {
					program = "open"
				}
				return exec.CommandContext(ctx, program, url).Run()
			}
			_, e := store.Login(ctx, false, auth.DefaultPort, notify, opener)
			return e
		},
		Logout: func(ctx context.Context) error { revoked, e := store.Logout(ctx); _ = revoked; return e },
	}
}
func configCmd() error {
	wd, e := os.Getwd()
	if e != nil {
		return e
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer cancel()
	opt := configOptions(config.Home(), wd)
	opt.Standalone = true
	return configui.Run(ctx, opt)
}
