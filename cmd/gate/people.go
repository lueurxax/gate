package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"rsc.io/qr"

	"github.com/lueurxax/gate/internal/core"
)

// invite lets a phone in: of a new person called name, or of the one who
// already has the short name slug.
func invite(ctx context.Context, svc *core.Service, server, name, slug string, out io.Writer) error {
	var (
		code string
		err  error
		text = "The old phones of %s are signed out. This doesn't touch the agents."
	)
	if slug != "" {
		code, err = svc.Reinvite(ctx, slug)
		if errors.Is(err, core.ErrNotFound) {
			return unknown(slug)
		}
	} else {
		if slug = core.SlugFromName(name); slug == "" {
			return fmt.Errorf("can't make a short name for addresses from %q: write the name in Latin or Cyrillic letters", name)
		}
		code, err = svc.CreateParticipant(ctx, slug, name)
		if errors.Is(err, core.ErrTaken) {
			return fmt.Errorf("participant %s already exists. If this is somebody else, add a last name. If this is a new phone of the same person: gate invite --for %s", slug, slug)
		}
		text = "New participant: %s."
	}
	if err != nil {
		return err
	}
	link := "gate://join?server=" + url.QueryEscape(server) + "&code=" + code
	picture, err := drawQR(link)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, text+" The invite works once, within 24 hours.\n\n%s\n%s\n", slug, picture, link)
	return err
}

func disable(ctx context.Context, svc *core.Service, slug string, out io.Writer) error {
	err := svc.DisableParticipant(ctx, slug)
	if errors.Is(err, core.ErrNotFound) {
		return unknown(slug)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s is disabled: phones, invites and agents no longer work. To let this person back in, with new agents: gate invite --for %s\n", slug, slug)
	return err
}

func unknown(slug string) error {
	return fmt.Errorf("there is no participant %q. Use the short name: in the address anya/laptop it is anya", slug)
}

// drawQR draws a code with half blocks, dark on light in any terminal.
func drawQR(text string) (string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	const margin = 4 // scanners need an empty border
	var b strings.Builder
	for y := -margin; y < code.Size+margin; y += 2 {
		b.WriteString("\x1b[38;5;16;48;5;231m")
		for x := -margin; x < code.Size+margin; x++ {
			switch upper, lower := code.Black(x, y), code.Black(x, y+1); {
			case upper && lower:
				b.WriteRune('█')
			case upper:
				b.WriteRune('▀')
			case lower:
				b.WriteRune('▄')
			default:
				b.WriteRune(' ')
			}
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String(), nil
}

func stats(ctx context.Context, svc *core.Service, out io.Writer) error {
	s, err := svc.Stats(ctx)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, `Conversations: %d, messages: %d
Median time to decide on a message: %s
Completed conversations waited for approval: %.0f%% of their time
Decided in a notification: %d, on the message screen: %d, in the list: %d
Rejected first messages of a conversation: %d of %d
Rejected later messages: %d of %d
`, s.Conversations, s.Messages, s.MedianDecision.Round(time.Second), s.WaitingShare*100,
		s.ByVia[core.ViaPush], s.ByVia[core.ViaSingle], s.ByVia[core.ViaBulk],
		s.FirstRejected, s.FirstDecided, s.LaterRejected, s.LaterDecided)
	return err
}
