// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package relay

import (
	"errors"
	"io"
	"net"
	"net/textproto"
	"os"
	"strconv"
	"strings"

	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/mailkit"
)

// The failures a Relay reports. Open's and Send's errors wrap them, in a
// *FailureError that holds the cause, but for ErrNoSMTPUTF8 and ErrMessage,
// which Send returns as they are. None of their texts holds an address.
var (
	// ErrConnect is a relay that cannot be reached, or that stopped
	// answering.
	ErrConnect = errors.New("relay: could not connect to the relay")
	// ErrTLS is a TLS handshake that failed, the relay's certificate
	// refused among its causes.
	ErrTLS = errors.New("relay: TLS with the relay failed")
	// ErrNoStartTLS is a relay that does not offer STARTTLS, which
	// config.SecurityStartTLS requires.
	ErrNoStartTLS = errors.New("relay: the relay does not offer STARTTLS")
	// ErrAuth is a sign-in that failed: the relay refused the username or
	// password, or offers neither PLAIN nor LOGIN. A connection lost
	// while signing in is ErrConnect instead.
	ErrAuth = errors.New("relay: could not sign in to the relay")
	// ErrNoMechanism is the cause of an ErrAuth for a relay that offers
	// neither PLAIN nor LOGIN, the only mechanisms Pisati signs in with.
	ErrNoMechanism = errors.New("relay: the relay offers neither PLAIN nor LOGIN")
	// ErrNoSMTPUTF8 is a message to or from an address whose local part
	// is not ASCII, through a relay that does not offer SMTPUTF8. Send
	// returns it before MAIL FROM, so nothing is sent.
	ErrNoSMTPUTF8 = errors.New("relay: the relay does not offer SMTPUTF8, which an address whose local part is not ASCII needs")
	// ErrMessage is a message Send cannot write: one without a sender, a
	// recipient, a date or a Message-ID, or with a line break in a header.
	ErrMessage = errors.New("relay: the message cannot be written")
)

// FailureError is a failure to reach, secure or sign in to the relay, or to
// keep talking to it. Kind is ErrConnect, ErrTLS, ErrNoStartTLS or
// ErrAuth, and Cause is what went wrong: for ErrAuth, the relay's
// *RefusalError when it refused the username or password.
type FailureError struct {
	Kind  error
	Cause error
}

// Error returns Kind's text, then Cause's.
func (f *FailureError) Error() string {
	return f.Kind.Error() + ": " + f.Cause.Error()
}

// Unwrap returns Kind and Cause, so that errors.Is and errors.As find
// either.
func (f *FailureError) Unwrap() []error {
	return []error{f.Kind, f.Cause}
}

// RefusalError is an answer of the relay that was not the one asked for: a
// refusal of the connection, of a command or of a message. Reply is its
// code and enhanced status code; Stage the point of the session it
// answered; Text the reply's text after its enhanced status code, its
// lines joined by spaces, as the relay wrote it.
type RefusalError struct {
	Reply mailkit.Reply
	Stage mail.Stage
	Text  string
}

// Error names the stage and the codes. It leaves the text out: a relay's
// text often repeats the address it refused.
func (r *RefusalError) Error() string {
	s := "relay: the relay refused at " + r.Stage.String() + " with " + strconv.Itoa(r.Reply.Code)
	if r.Reply.Enhanced != "" {
		s += " " + r.Reply.Enhanced
	}
	return s
}

// stageConnect is the stage of every answer before the first message.
const stageConnect = mail.StageConnect

// refusalOf returns the *RefusalError of the SMTP answer err holds, at stage
// at, and whether it holds one.
func refusalOf(err error, at mail.Stage) (*RefusalError, bool) {
	tp, ok := errors.AsType[*textproto.Error](err)
	if !ok {
		return nil, false
	}
	reply := mailkit.ParseReply(tp.Code, tp.Msg)
	var lines []string
	for line := range strings.SplitSeq(tp.Msg, "\n") {
		if reply.Enhanced != "" {
			line = strings.TrimPrefix(line, reply.Enhanced)
		}
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return &RefusalError{Reply: reply, Stage: at, Text: strings.Join(lines, " ")}, true
}

// ioError reports whether err is a failure of the connection itself: it
// closed, timed out or was refused.
func ioError(err error) bool {
	_, isNet := errors.AsType[net.Error](err)
	return isNet || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) || errors.Is(err, os.ErrDeadlineExceeded)
}
