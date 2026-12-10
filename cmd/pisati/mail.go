// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"

	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/mail"
	"github.com/divbast/pisati/internal/mailkit"
	"github.com/divbast/pisati/internal/relay"
	"github.com/divbast/pisati/internal/telemetry"
	"github.com/divbast/pisati/internal/web/msg"
)

// mailCmd is pisati mail.
type mailCmd struct {
	Test mailTestCmd `cmd:"" help:"Send a test message to address through the relay the smtp section names. Print each step as it passes; when one fails, print why, and exit 1. It needs no database, so pisati serve can keep running."`
}

// mailTestCmd is pisati mail test.
type mailTestCmd struct {
	Address string `arg:"" help:"The email address to send the test message to."`
}

// mailOff is the line of a mail command run with mail off.
const mailOff = "nothing was sent: mail is off. Set the smtp section first"

// Run sends the relay test message to c's address through the configured
// relay: it reads the settings, the relay's password and its CA file, and
// no database. It prints each step it passes on stdout, one a line, and
// returns the first failure as one line. A relay that does not offer
// SMTPUTF8 is a step too; with an address whose part before the @ is not
// ASCII it is also the failure, and nothing more is printed.
func (c mailTestCmd) Run(ctx context.Context, h Host) error {
	return untilHalt(h, func() error {
		cfg, creds, err := loadConfig(ctx, h)
		if err != nil {
			return err
		}
		if !cfg.SMTP.On() {
			return errors.New(mailOff)
		}
		to, err := mailkit.ParseAddress(c.Address)
		if err != nil {
			return addressRefused(err)
		}
		log := telemetry.NewLogger(h.Stderr, cfg.Log)
		pw, pwErr := loadSMTPPassword(ctx, cfg.SMTP.Password, creds, log)
		roots, rootsErr := loadRelayRoots(ctx, cfg.SMTP.CAFile)
		if err := errors.Join(pwErr, rootsErr); err != nil {
			return err
		}
		host, _ := cfg.SMTP.Host.Get()
		site := cfg.Server.BaseURL.Hostname()
		r, err := relay.New(relay.Options{
			Host: host, Port: cfg.SMTP.Port, Security: cfg.SMTP.Security,
			Username: cfg.SMTP.Username, Password: pw, Roots: roots, Helo: site,
		})
		if err != nil {
			return err
		}
		m, err := relayTestMessage(h, cfg, site)
		if err != nil {
			return err
		}
		var printErr error
		err = r.Check(ctx, to, m, func(s relay.Step, detail string) {
			if line := stepLine(s, detail, host); line != "" && printErr == nil {
				_, printErr = fmt.Fprintln(h.Stdout, line)
			}
		})
		if printErr != nil {
			return printErr
		}
		return checkFailure(err, cfg.SMTP)
	})
}

// relayTestMessage returns the message mail test sends, from the site
// named site at cfg's sender, dated now, with a Message-ID of the base
// URL's host.
func relayTestMessage(h Host, cfg config.Config, site string) (relay.Message, error) {
	var random [16]byte
	if _, err := io.ReadFull(h.Rand, random[:]); err != nil {
		return relay.Message{}, fmt.Errorf("the message's ID needs random bytes, which Pisati cannot read: %w", err)
	}
	return relay.Message{
		Envelope:  mail.Envelope{From: mail.Sender{Name: site, Address: cfg.SMTP.Sender}},
		Subject:   msg.MailRelayTestSubject(msg.English),
		Date:      h.Clock().UTC(),
		MessageID: mailkit.MessageID(random, cfg.Server.BaseURL.Hostname()),
		Flowed:    mailkit.EncodeFlowed(msg.MailRelayTestBody(msg.English, site)+"\n", mailkit.FlowedWidth),
	}, nil
}

// stepLine returns the line of the step s, with its detail, for the relay
// at host.
func stepLine(s relay.Step, detail, host string) string {
	switch s {
	case relay.StepConnected:
		return "connected to " + detail
	case relay.StepTLS:
		return "TLS " + detail + " verified for " + host
	case relay.StepAuth:
		return "signed in as " + detail
	case relay.StepSMTPUTF8:
		return "the relay offers SMTPUTF8"
	case relay.StepNoSMTPUTF8:
		return "the relay does not offer SMTPUTF8: addresses whose part before the @ is not ASCII will not get mail"
	case relay.StepAccepted:
		return "the relay accepted the message for " + detail
	}
	return ""
}

// checkFailure returns the line of a Check that failed with err, for the
// relay s: nil when err is nil, and errReported for an address the relay
// cannot take, whose step line said so already. A failure it does not
// know, a stop among them, is returned as it is.
func checkFailure(err error, s config.SMTP) error {
	if err == nil {
		return nil
	}
	host, _ := s.Host.Get()
	addr := host + ":" + strconv.Itoa(s.Port)
	failure, isFailure := errors.AsType[*relay.Failure](err)
	refusal, isRefusal := errors.AsType[*relay.Refusal](err)
	switch {
	case errors.Is(err, relay.ErrNoSMTPUTF8):
		return errReported
	case errors.Is(err, relay.ErrNoStartTLS):
		return fmt.Errorf("the relay does not offer STARTTLS, which Pisati requires on port %d. Use smtp.security = "+
			`"tls" if it takes implicit TLS`, s.Port)
	case errors.Is(err, relay.ErrTLS) && isFailure:
		return fmt.Errorf("the relay's certificate was not accepted: %s. If your relay uses a private CA, set smtp.ca_file",
			innermost(failure.Cause))
	case errors.Is(err, relay.ErrAuth) && isRefusal:
		return fmt.Errorf("the relay refused the username or password (%d)", refusal.Reply.Code)
	case errors.Is(err, relay.ErrNoMechanism):
		return errors.New("the relay offers neither PLAIN nor LOGIN, the only ways Pisati signs in, so it did not sign in")
	case isRefusal && refusal.Stage == mail.StageConnect:
		return fmt.Errorf("could not connect to %s: %s", addr, replyLine(refusal))
	case isRefusal:
		codes := strconv.Itoa(refusal.Reply.Code)
		if refusal.Reply.Enhanced != "" {
			codes += " " + refusal.Reply.Enhanced
		}
		// The relay's text, as it wrote it, with no full stop added.
		return &asWritten{err: fmt.Errorf("the relay refused the message (%s): %s", codes, printable(refusal.Text))}
	case errors.Is(err, relay.ErrConnect) && isFailure:
		return fmt.Errorf("could not connect to %s: %s", addr, innermost(failure.Cause))
	}
	return err
}

// innermost returns what the innermost error err wraps says, as reason
// does, following the first error of a join, too: the operating system's
// or the TLS library's own words, such as "connection refused".
func innermost(err error) string {
	for {
		if inner := errors.Unwrap(err); inner != nil {
			err = inner
			continue
		}
		if j, ok := err.(interface{ Unwrap() []error }); ok {
			if inner := j.Unwrap(); len(inner) > 0 && inner[0] != nil {
				err = inner[0]
				continue
			}
		}
		return err.Error()
	}
}

// replyLine returns the relay's reply r as it wrote it: its codes, then
// its text.
func replyLine(r *relay.Refusal) string {
	line := strconv.Itoa(r.Reply.Code)
	if r.Reply.Enhanced != "" {
		line += " " + r.Reply.Enhanced
	}
	if r.Text != "" {
		line += " " + printable(r.Text)
	}
	return line
}

// printable returns s, a relay's text, with each control character
// replaced by a space, so that it cannot move the terminal's cursor.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// addressRefused returns the line of an address mail test cannot send to,
// saying why without repeating it.
func addressRefused(err error) error {
	why := "it is not written as name@domain, with one @ and no spaces"
	if ae, ok := errors.AsType[*mailkit.AddressError](err); ok {
		switch ae.Reason {
		case mailkit.ReasonSyntax:
		case mailkit.ReasonDisplayName:
			why = "it has a display name, a comment or angle brackets"
		case mailkit.ReasonQuoted:
			why = "the part before the @ is in quotes"
		case mailkit.ReasonLocalTooLong:
			why = "the part before the @ is longer than 64 bytes"
		case mailkit.ReasonTooLong:
			why = "it is longer than 254 bytes"
		case mailkit.ReasonDomain:
			why = "the part after the @ is not a domain Pisati can use"
		case mailkit.ReasonIPLiteral:
			why = "the part after the @ is an IP address"
		}
	}
	return fmt.Errorf("nothing was sent: the address given is not one Pisati can send to, because %s. Give one address "+
		"alone, such as name@example.org", why)
}
