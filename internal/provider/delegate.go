package provider

import (
	"context"
	"encoding/json"
	"strings"
)

// Providers that hand the whole turn to an agent (ACP agents, the Claude Code CLI) share one small transcript
// format, {"role":"user"|"assistant","text":...,"images":[...]}. The agent keeps its own history; this copy is for
// showing, resuming and undoing.

type delImage struct {
	Name string `json:"name,omitempty"`
	MIME string `json:"mime"`
	Data []byte `json:"data"`
}

type delItem struct {
	Role   string     `json:"role"`
	Text   string     `json:"text"`
	Images []delImage `json:"images,omitempty"`
}

func delMarshal(it delItem) Item { b, _ := json.Marshal(it); return b }

func delUser(text string) Item { return delMarshal(delItem{Role: "user", Text: text}) }

func delUserImages(text string, imgs []Image) Item {
	it := delItem{Role: "user", Text: text}
	for _, im := range imgs {
		it.Images = append(it.Images, delImage{im.Name, im.MIME, im.Data})
	}
	return delMarshal(it)
}

func delAssistant(text string) Item { return delMarshal(delItem{Role: "assistant", Text: text}) }

// delText is the visible text of an item: role and text, or "" for what is not a message.
func delText(item Item) (string, string) {
	var it delItem
	if json.Unmarshal(item, &it) != nil || (it.Role != "user" && it.Role != "assistant") {
		return "", ""
	}
	return it.Role, it.Text
}

func delShape(item Item) Shape {
	var it delItem
	_ = json.Unmarshal(item, &it)
	if it.Role == "assistant" {
		return Shape{Kind: KindAssistant}
	}
	return Shape{Kind: KindUser}
}

// delStart is where the messages new to the agent begin: just after the last assistant item. Everything before it
// is already in the agent's own history.
func delStart(items []Item) int {
	start := len(items)
	for start > 0 {
		var it delItem
		if json.Unmarshal(items[start-1], &it) == nil && it.Role == "assistant" {
			break
		}
		start--
	}
	return start
}

// delPrompt is the text and pictures of the given user items.
func delPrompt(items []Item) (texts []string, images []delImage) {
	for _, raw := range items {
		var it delItem
		if json.Unmarshal(raw, &it) != nil {
			continue
		}
		if strings.TrimSpace(it.Text) != "" {
			texts = append(texts, it.Text)
		}
		images = append(images, it.Images...)
	}
	return texts, images
}

const recapLimit = 20000

// delRecap is the earlier conversation as plain text (the newest part when it is long), for an agent that has none
// of it: a fork, or a conversation the agent lost.
func delRecap(items []Item) string {
	var lines []string
	for _, raw := range items {
		if role, text := delText(raw); role != "" && strings.TrimSpace(text) != "" {
			lines = append(lines, role+": "+text)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	s := strings.Join(lines, "\n\n")
	if len(s) > recapLimit {
		s = "…" + s[len(s)-recapLimit:]
	}
	return "[Earlier conversation in this session, for context; you have no other memory of it]\n" + s +
		"\n[End of the earlier conversation]"
}

// EnvSetter is implemented by delegating providers that start a process: it sets the environment the process gets
// (nil: inherit the person's own).
type EnvSetter interface{ SetEnviron(env []string) }

// ModelChoice is a model a delegated agent can use.
type ModelChoice struct{ ID, Name string }

// ModelSwitcher is implemented by delegating providers that can list and change their model.
type ModelSwitcher interface {
	ModelList(ctx context.Context) (models []ModelChoice, current string, err error)
	UseModel(ctx context.Context, id string) error
}

// CallContextReporter is implemented by delegating providers that report each turn's last-call prompt size in
// Usage.Context. A session's context saved without that measurement is their summed input, not the context.
type CallContextReporter interface{ ReportsCallContext() bool }
