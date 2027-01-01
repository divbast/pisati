// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package relay

import (
	"context"
	"crypto/tls"
	"strings"

	"github.com/pisati-platform/pisati/internal/mailkit"
)

// Step is a point a Check got past. The zero Step is unspecified: Check
// never reports it.
type Step uint8

// The steps of a Check, in the order it reports them.
const (
	// StepConnected is the relay's host and port, dialled. Its detail is
	// the address dialled, host:port.
	StepConnected Step = iota + 1
	// StepTLS is TLS, up and the relay's certificate verified. Its detail
	// is the version, such as 1.3.
	StepTLS
	// StepAuth is the sign-in, done. Its detail is the username.
	StepAuth
	// StepSMTPUTF8 is a relay that offers SMTPUTF8. Its detail is empty.
	StepSMTPUTF8
	// StepNoSMTPUTF8 is a relay that does not offer SMTPUTF8, so that an
	// address whose local part is not ASCII gets no mail. Its detail is
	// empty.
	StepNoSMTPUTF8
	// StepAccepted is the message, accepted. Its detail is the
	// recipient's address.
	StepAccepted
)

// String names the step for a log, as in smtputf8; "" for the zero Step
// and any value no constant names.
func (s Step) String() string {
	switch s {
	case StepConnected:
		return "connected"
	case StepTLS:
		return "tls"
	case StepAuth:
		return "auth"
	case StepSMTPUTF8:
		return "smtputf8"
	case StepNoSMTPUTF8:
		return "no-smtputf8"
	case StepAccepted:
		return "accepted"
	}
	return ""
}

// Check opens a connection to the relay, sends m to to, and closes it,
// calling step for each Step it gets past, in order, with the step's
// detail; then it returns the first failure, as Open and Send return
// them. It reports StepSMTPUTF8 or StepNoSMTPUTF8 on every run that signs
// in, before the message. m's recipient is to, whatever m's envelope
// says.
func (r *Relay) Check(ctx context.Context, to mailkit.Address, m Message, step func(Step, string)) error {
	c, op, err := r.open(ctx)
	if op.connected {
		step(StepConnected, r.addr)
	}
	if op.version != 0 {
		step(StepTLS, strings.TrimPrefix(tls.VersionName(op.version), "TLS "))
	}
	if err != nil {
		return err
	}
	step(StepAuth, r.o.Username)
	if c.SMTPUTF8() {
		step(StepSMTPUTF8, "")
	} else {
		step(StepNoSMTPUTF8, "")
	}
	m.Envelope.To = to
	err = c.Send(ctx, m)
	if err == nil {
		step(StepAccepted, to.String())
	}
	//nolint:errcheck // the relay has answered for the message: a QUIT that fails after it changes nothing Check reports, and Close closes the connection whatever QUIT does
	c.Close()
	return err
}
