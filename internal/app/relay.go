// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"

	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/relay"
)

// Relay is the operator's mail relay, as the senders of mail use it:
// RelayOf in Pisati, a fake in tests.
type Relay interface {
	// Open dials the relay, secures the connection and signs in, as
	// relay.Relay.Open does, refusing what it refuses.
	Open(ctx context.Context) (RelayConn, error)
}

// RelayConn is one open connection to the relay, which sends one message
// at a time, as relay.Conn does.
type RelayConn interface {
	// Send sends m, and returns what relay.Conn.Send returns.
	Send(ctx context.Context, m relay.Message) error
	// Close says QUIT and closes the connection.
	Close() error
}

// SMTPRelay is a relay.Relay seen as a Relay. Make one with RelayOf; the
// zero SMTPRelay has no relay, and Open returns an error.
type SMTPRelay struct {
	r *relay.Relay
}

// RelayOf returns r as a Relay.
func RelayOf(r *relay.Relay) SMTPRelay {
	return SMTPRelay{r: r}
}

// Open opens a connection to the relay, as relay.Relay.Open does.
func (s SMTPRelay) Open(ctx context.Context) (RelayConn, error) {
	if s.r == nil {
		return nil, errors.New("app.SMTPRelay.Open was called on an SMTPRelay that app.RelayOf did not make, " + bug)
	}
	c, err := s.r.Open(ctx)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// codeClosing is the code of a relay that is closing the connection.
const codeClosing = 421

// outcomeOf returns what a send that returned err came to for its
// recipient: Accepted for none; Unsendable for an address that needs
// SMTPUTF8 on a relay without it; for the relay's refusal, what
// mail.Judge says of its class at its stage; and RelayFault for any other
// failure, such as a connection lost, and for the code 421, with which a
// relay says it is closing whoever the recipient is (RFC 5321, section
// 4.2.1). A RelayFault counts against no recipient.
func outcomeOf(err error) mail.Outcome {
	if err == nil {
		return mail.Accepted{}
	}
	if errors.Is(err, relay.ErrNoSMTPUTF8) {
		return mail.Unsendable{}
	}
	if r, ok := errors.AsType[*relay.RefusalError](err); ok && r.Reply.Code != codeClosing {
		return mail.Judge(r.Reply.Class(), r.Stage)
	}
	return mail.RelayFault{}
}

// relayFault returns the stage and the code the relay failed at, for the
// operator's log: tls for a TLS that failed, auth for a sign-in that
// failed, or else the stage of the relay's refusal, or connect; and the
// code of the relay's refusal, 0 for none. Its text is left out, as it may quote
// the recipient's address.
func relayFault(err error) (stage string, code int) {
	r, refused := errors.AsType[*relay.RefusalError](err)
	if refused {
		code = r.Reply.Code
	}
	// A sign-in or a TLS that failed is named so, even when the relay's
	// refusal is its cause.
	switch {
	case errors.Is(err, relay.ErrTLS), errors.Is(err, relay.ErrNoStartTLS):
		return "tls", code
	case errors.Is(err, relay.ErrAuth), errors.Is(err, relay.ErrNoMechanism):
		return "auth", code
	case refused:
		return r.Stage.String(), code
	}
	return mail.StageConnect.String(), 0
}
