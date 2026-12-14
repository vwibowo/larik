package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"larik/internal/config"
	"larik/internal/tools"
	"larik/internal/web"
)

func runWeb(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: larik web search QUERY | larik web fetch URL")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	cfg, err := config.Load(cwd)
	if err != nil {
		return err
	}
	ctx := context.Background()
	env := tools.NewEnv(cwd)
	var result tools.Result
	switch args[0] {
	case "search":
		s, e := web.NewSearcher(cfg.Web.Search)
		if e != nil {
			return e
		}
		if s == nil {
			return fmt.Errorf("configure web.search with brave, tavily or searxng in personal settings")
		}
		b, _ := json.Marshal(map[string]string{"query": strings.Join(args[1:], " ")})
		result = (web.SearchTool{S: s}).Run(ctx, env, b)
	case "fetch":
		if cfg.Web.FetchDisabled {
			return fmt.Errorf("web fetch is disabled")
		}
		if len(args) != 2 {
			return fmt.Errorf("fetch requires one URL")
		}
		b, _ := json.Marshal(map[string]string{"url": args[1]})
		result = (web.FetchTool{F: web.NewFetcher()}).Run(ctx, env, b)
	default:
		return fmt.Errorf("unknown web action %q", args[0])
	}
	if result.IsError {
		return fmt.Errorf("%s", result.Content)
	}
	fmt.Println(result.Content)
	return nil
}
