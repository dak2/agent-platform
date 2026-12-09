package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"

	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"
	"github.com/slack-go/slack/socketmode"

	"github.com/dak2/agent-platform/internal/intake"
)

// Not an HTTP Events API endpoint: Socket Mode dials out, so the desktop opens no inbound port.
// https://docs.slack.dev/apis/events-api/using-socket-mode/
func main() {
	appToken := mustEnv("SLACK_APP_TOKEN", "xapp-")
	botToken := mustEnv("SLACK_BOT_TOKEN", "xoxb-")
	owners := split(os.Getenv("FACTORY_SLACK_OWNERS"))
	if len(owners) == 0 {
		log.Fatal("FACTORY_SLACK_OWNERS is empty: set the Slack member IDs allowed to command the factory")
	}
	bin := env("ORCHESTRATOR_BIN", "bin/orchestrator")
	// Not rely on .env alone: build runs wait for CI on a private repo, which needs a token (same as harness-loop.sh).
	if os.Getenv("GITHUB_TOKEN") == "" {
		out, err := exec.Command("gh", "auth", "token").Output()
		if err != nil {
			log.Fatalf("GITHUB_TOKEN is empty and `gh auth token` failed: %v", err)
		}
		os.Setenv("GITHUB_TOKEN", strings.TrimSpace(string(out)))
	}

	api := slack.New(botToken, slack.OptionAppLevelToken(appToken))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, api, owners, intake.Exec(bin)); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, api *slack.Client, owners []string, exec intake.RunFunc) error {
	sm := socketmode.New(api)
	q := intake.NewQueue(4)
	b := &bot{api: api, owners: owners, q: q, seen: map[string]bool{}}
	go q.Work(ctx, exec)
	go func() {
		for evt := range sm.Events {
			b.handle(sm, evt)
		}
	}()
	return sm.RunContext(ctx)
}

type bot struct {
	api    *slack.Client
	owners []string
	q      *intake.Queue
	mu     sync.Mutex
	seen   map[string]bool
}

func (b *bot) handle(sm *socketmode.Client, evt socketmode.Event) {
	if evt.Type != socketmode.EventTypeEventsAPI {
		return
	}
	// Not ack after the work: Slack retries unacked envelopes and the run takes minutes.
	sm.Ack(*evt.Request)
	ev, ok := evt.Data.(slackevents.EventsAPIEvent)
	if !ok || ev.Type != slackevents.CallbackEvent {
		return
	}
	switch e := ev.InnerEvent.Data.(type) {
	case *slackevents.AppMentionEvent:
		b.command(e.User, e.Channel, root(e.ThreadTimeStamp, e.TimeStamp), e.TimeStamp, e.Text)
	case *slackevents.MessageEvent:
		// Not edits, joins or bot posts: only a person's new DM is a command.
		if e.ChannelType == "im" && e.SubType == "" && e.BotID == "" {
			b.command(e.User, e.Channel, root(e.ThreadTimeStamp, e.TimeStamp), e.TimeStamp, e.Text)
		}
	}
}

func (b *bot) command(user, channel, thread, ts, text string) {
	if !b.first(channel + "/" + ts) {
		return
	}
	reply := func(s string) {
		if _, _, err := b.api.PostMessage(channel, slack.MsgOptionText(s, false), slack.MsgOptionTS(thread)); err != nil {
			log.Printf("post to %s: %v", channel, err)
		}
	}
	// Not parse first: help and parse errors would show non-owners the command set.
	if !intake.Owner(user, b.owners) {
		log.Printf("denied %s", user)
		reply("Not allowed.")
		return
	}
	cmd, err := intake.Parse(text)
	if err != nil {
		reply(err.Error() + ". " + intake.Help())
		return
	}
	if cmd.Help {
		reply(intake.Help())
		return
	}
	switch intake.Decide(intake.SourceSlack, user, b.owners, cmd.Kind) {
	case intake.ActionDeny:
		reply("Not allowed.")
		return
	case intake.ActionConfirm:
		// Not a Slack button yet: only voice needs confirmation, and voice is not built.
		reply("This needs confirmation, which is not built yet.")
		return
	}
	if !b.q.Submit(intake.Job{Kind: cmd.Kind, Task: cmd.Task, Reply: reply}) {
		reply("Busy: the queue is full. Try again later.")
		return
	}
	reply(fmt.Sprintf("Queued `%s`. I will reply in this thread.", cmd.Kind))
}

func (b *bot) first(key string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	// Not an LRU: a reset only risks a duplicate after 1,000 messages, and Slack retries arrive within minutes.
	if len(b.seen) > 1000 {
		b.seen = map[string]bool{}
	}
	if b.seen[key] {
		return false
	}
	b.seen[key] = true
	return true
}

func root(thread, ts string) string {
	if thread != "" {
		return thread
	}
	return ts
}

func mustEnv(k, prefix string) string {
	v := os.Getenv(k)
	if !strings.HasPrefix(v, prefix) {
		log.Fatalf("%s must start with %s", k, prefix)
	}
	return v
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func split(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
