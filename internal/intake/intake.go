package intake

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/dak2/agent-platform/internal/factory"
)

type Source string

const (
	SourceSlack Source = "slack"
	SourceWeb   Source = "web"
	SourceVoice Source = "voice"
)

type Action string

const (
	ActionRun     Action = "run"
	ActionConfirm Action = "confirm"
	ActionDeny    Action = "deny"
)

type Command struct {
	Help bool
	Kind factory.Kind
	Task string
}

// Not only <@U123>: Slack may also send <@U123|name>.
var mention = regexp.MustCompile(`<@[A-Z0-9]+(\|[^>]*)?>`)

// Not Slack's &amp; escapes in tasks: agents would see them verbatim.
var unescape = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")

func Parse(text string) (Command, error) {
	text = strings.TrimSpace(unescape.Replace(mention.ReplaceAllString(text, "")))
	// Not cut at " " only: phone keyboards send newlines and Japanese IMEs send U+3000.
	word, task := text, ""
	if i := strings.IndexFunc(text, unicode.IsSpace); i >= 0 {
		word, task = text[:i], text[i:]
	}
	word = strings.ToLower(word)
	if word == "" || word == "help" {
		return Command{Help: true}, nil
	}
	k := factory.Kind(word)
	if !slices.Contains(factory.Kinds, k) {
		return Command{}, fmt.Errorf("unknown kind %q", word)
	}
	task = strings.TrimSpace(task)
	if task == "" {
		return Command{}, fmt.Errorf("%s needs a task", word)
	}
	return Command{Kind: k, Task: task}, nil
}

// Not allow-by-default: an unset owner list must lock everyone out.
func Owner(user string, owners []string) bool {
	return user != "" && slices.Contains(owners, user)
}

func Decide(src Source, user string, owners []string, k factory.Kind) Action {
	if !Owner(user, owners) {
		return ActionDeny
	}
	switch src {
	case SourceSlack, SourceWeb:
		return ActionRun
	case SourceVoice:
		// Not run voice builds directly: a mishearing would spend a whole loop and open a PR.
		if factory.Route(k).Loop {
			return ActionConfirm
		}
		return ActionRun
	}
	return ActionDeny
}

func Help() string {
	var ks []string
	for _, k := range factory.Kinds {
		ks = append(ks, string(k))
	}
	return "Usage: <kind> <task>. Kinds: " + strings.Join(ks, ", ") +
		". Example: build add a --json flag to kagent-chat"
}
