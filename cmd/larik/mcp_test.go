package main

import (
	"strings"
	"testing"
)

func TestParseMCPArgs(t *testing.T) {
	req, err := parseMCPArgs([]string{"call", "gh", "get_issue", `{"n":1}`}, nil)
	if err != nil || req.Server != "gh" || req.Tool != "get_issue" || string(req.Arguments) != `{"n":1}` {
		t.Fatalf("call = %+v %v", req, err)
	}
	req, err = parseMCPArgs([]string{"call", "gh", "get_issue", "-"}, strings.NewReader(" {\"n\":2}\n"))
	if err != nil || string(req.Arguments) != `{"n":2}` {
		t.Fatalf("stdin = %+v %v", req, err)
	}
	if req, err = parseMCPArgs([]string{"call", "gh", "list_repos"}, nil); err != nil || string(req.Arguments) != "{}" {
		t.Fatalf("no arguments = %+v %v", req, err)
	}
	if req, err = parseMCPArgs([]string{"list", "gh"}, nil); err != nil || req.Server != "gh" {
		t.Fatalf("list = %+v %v", req, err)
	}
	if req, err = parseMCPArgs([]string{"read", "docs", "note://x"}, nil); err != nil || req.Tool != "note://x" {
		t.Fatalf("read = %+v %v", req, err)
	}
	for _, bad := range [][]string{nil, {"call", "gh"}, {"call", "gh", "t", "[1]"}, {"describe", "gh"}, {"frob"}} {
		if _, err := parseMCPArgs(bad, nil); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
