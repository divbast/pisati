// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package relay

import (
	"context"
	"errors"
	"fmt"
	"io"
	netmail "net/mail"
	"net/textproto"
	"strings"
	"time"
	"unicode"

	gomail "github.com/wneessen/go-mail"

	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/mailkit"
)

// Message is one message to send: who it goes from and to, with the
// header fields its kind needs; its subject, date and Message-ID; and its
// text, laid out as format=flowed, with an HTML version or none.
type Message struct {
	// Envelope is who the message goes from and to, and its kind's own
	// header fields, each written as it is.
	Envelope mail.Envelope
	// Subject is the subject, which go-mail encodes (RFC 2047) when it is
	// not ASCII. It holds no line break.
	Subject string
	// Date is when the message is sent, written in UTC.
	Date time.Time
	// MessageID is the Message-ID, in angle brackets, as
	// mailkit.MessageID writes it.
	MessageID string
	// Flowed is the text, as mailkit.EncodeFlowed lays it out.
	Flowed string
	// HTML is the HTML version, or "" for a message of text alone.
	HTML string
}

// The parts' media types, each with charset=utf-8 after it.
const (
	// flowedType is the text part's type (RFC 3676), its lines
	// soft-broken with a trailing space that is part of the text.
	flowedType gomail.ContentType = "text/plain; format=flowed; delsp=no"
	// charset is the parts' and the encoded words' character set.
	charset gomail.Charset = "utf-8"
	// maxLine is the length RFC 5322 section 2.1.1 asks lines to keep
	// under, without their CRLF: header fields are folded to it where a
	// space allows.
	maxLine = 78
)

// Send sends m through the relay, with a deadline of MessageTimeout for
// the whole message and IOTimeout for each command. The message has the
// header fields From, To, Subject, Date, Message-ID and MIME-Version,
// then the envelope's own; it is one text/plain part when m.HTML is
// empty, and otherwise multipart/alternative, text first. Each part is
// quoted-printable, so that a long line of the text stays legal.
//
// It returns ErrMessage when m cannot be written, and ErrNoSMTPUTF8 when
// the sender's or the recipient's local part is not ASCII and the relay
// does not offer SMTPUTF8, both before MAIL FROM, so nothing is sent. It
// returns a *RefusalError when the relay refuses MAIL FROM, RCPT TO, DATA or
// the message, at mail.StageMailFrom, StageRcpt or StageData; the
// connection stays open for another message. It returns a *FailureError
// wrapping ErrConnect when the connection fails, after which the Conn
// sends nothing more. When ctx ends, the connection fails at once, with
// an error that wraps ctx's.
func (c *Conn) Send(ctx context.Context, m Message) error {
	msg, err := m.build()
	if err != nil {
		return err
	}
	e := m.Envelope
	if (!e.From.Address.ASCII() || !e.To.ASCII()) && !c.SMTPUTF8() {
		return ErrNoSMTPUTF8
	}
	ctx, cancel := context.WithTimeout(ctx, c.r.o.MessageTimeout)
	defer cancel()
	stop := context.AfterFunc(ctx, c.wire.abort)
	defer stop()
	return stopped(ctx, c.send(msg, path(e.From.Address.String()), path(e.To.String())))
}

// send runs one transaction: MAIL FROM, RCPT TO, DATA, the message, and
// its end.
func (c *Conn) send(msg *gomail.Msg, from, to string) error {
	if err := c.step(mail.StageMailFrom, func() error { return c.smtp.Mail(from) }); err != nil {
		return err
	}
	if err := c.step(mail.StageRcpt, func() error { return c.smtp.Rcpt(to) }); err != nil {
		return err
	}
	var data io.WriteCloser
	if err := c.step(mail.StageData, func() error {
		w, err := c.smtp.Data()
		data = w
		return err
	}); err != nil {
		return err
	}
	if err := c.smtp.UpdateDeadline(c.r.o.IOTimeout); err != nil {
		return &FailureError{Kind: ErrConnect, Cause: err}
	}
	if _, err := msg.WriteTo(data); err != nil {
		return &FailureError{Kind: ErrConnect, Cause: err}
	}
	return c.step(mail.StageData, data.Close)
}

// step runs one command with a fresh IOTimeout, and returns its refusal at
// stage at, after resetting the transaction so the connection can take
// another message; or a *FailureError wrapping ErrConnect when the connection
// failed.
func (c *Conn) step(at mail.Stage, command func() error) error {
	if err := c.smtp.UpdateDeadline(c.r.o.IOTimeout); err != nil {
		return &FailureError{Kind: ErrConnect, Cause: err}
	}
	err := command()
	if err == nil {
		return nil
	}
	refusal, ok := refusalOf(err, at)
	if !ok {
		return &FailureError{Kind: ErrConnect, Cause: err}
	}
	// A refusal of the end of DATA has closed the transaction already,
	// and RSET is harmless then.
	if resetErr := c.smtp.Reset(); resetErr != nil && !isReply(resetErr) {
		return &FailureError{Kind: ErrConnect, Cause: errors.Join(refusal, resetErr)}
	}
	return refusal
}

// isReply reports whether err is an SMTP answer.
func isReply(err error) bool {
	_, ok := errors.AsType[*textproto.Error](err)
	return ok
}

// path returns addr as SMTP's MAIL FROM and RCPT TO take it, in angle
// brackets.
func path(addr string) string {
	return (&netmail.Address{Address: addr}).String()
}

// encodedStart is how an RFC 2047 encoded word starts.
const encodedStart = "=?"

// build returns m as go-mail's message, or ErrMessage when it cannot be
// written.
func (m Message) build() (*gomail.Msg, error) {
	e := m.Envelope
	switch {
	case e.From.Address.IsZero() || e.To.IsZero():
		return nil, fmt.Errorf("%w: it has no sender or no recipient", ErrMessage)
	case m.Date.IsZero():
		return nil, fmt.Errorf("%w: it has no date", ErrMessage)
	case !messageID(m.MessageID):
		return nil, fmt.Errorf("%w: its Message-ID is not one", ErrMessage)
	case strings.ContainsAny(e.From.Name, "\r\n\x00") || strings.ContainsAny(m.Subject, "\r\n\x00"):
		return nil, fmt.Errorf("%w: the sender's name or the subject holds a line break or a NUL", ErrMessage)
	}
	if err := checkFields(e.Headers); err != nil {
		return nil, err
	}
	msg := gomail.NewMsg(gomail.WithNoDefaultUserAgent(), gomail.WithCharset(charset))
	// go-mail writes a text that looks encoded as it is, and a mail client
	// would decode it.
	if strings.Contains(e.From.Name, encodedStart) {
		from := mailkit.EncodeWords(e.From.Name) + " " + path(e.From.Address.String())
		msg.SetGenHeaderPreformatted(gomail.Header(gomail.HeaderFrom), fold("From", from))
	} else {
		msg.FromMailAddress(&netmail.Address{Name: e.From.Name, Address: e.From.Address.String()})
	}
	msg.ToMailAddress(&netmail.Address{Address: e.To.String()})
	if !e.ReplyTo.IsZero() {
		msg.ReplyToMailAddress(&netmail.Address{Address: e.ReplyTo.String()})
	}
	if strings.Contains(m.Subject, encodedStart) {
		msg.SetGenHeaderPreformatted(gomail.HeaderSubject, fold("Subject", mailkit.EncodeWords(m.Subject)))
	} else {
		msg.Subject(m.Subject)
	}
	msg.SetDateWithValue(m.Date.UTC())
	msg.SetMessageIDWithValue(strings.TrimSuffix(strings.TrimPrefix(m.MessageID, "<"), ">"))
	for _, h := range e.Headers {
		msg.SetGenHeaderPreformatted(gomail.Header(h.Name), fold(h.Name, h.Value))
	}
	msg.SetBodyString(flowedType, m.Flowed, gomail.WithPartEncoding(gomail.EncodingQP))
	if m.HTML != "" {
		msg.AddAlternativeString(gomail.TypeTextHTML, m.HTML, gomail.WithPartEncoding(gomail.EncodingQP))
	}
	return msg, nil
}

// checkFields returns ErrMessage for a header field that cannot be written,
// or that is one of the message's own.
func checkFields(headers []mail.Header) error {
	for _, h := range headers {
		if !fieldName(h.Name) || strings.ContainsAny(h.Value, "\r\n\x00") {
			return fmt.Errorf("%w: a header field has a name that is not one, or a line break in its value", ErrMessage)
		}
		if ownField(h.Name) {
			return fmt.Errorf("%w: a header field is one the message writes itself", ErrMessage)
		}
	}
	return nil
}

// messageID reports whether id is a Message-ID in angle brackets, with no
// space, control character or further angle bracket.
func messageID(id string) bool {
	inner, ok := strings.CutPrefix(id, "<")
	if !ok {
		return false
	}
	inner, ok = strings.CutSuffix(inner, ">")
	return ok && strings.Contains(inner, "@") && !strings.ContainsFunc(inner, func(r rune) bool {
		return r <= ' ' || r >= unicode.MaxASCII || r == '<' || r == '>'
	})
}

// fieldName reports whether name is a header field's name: printable ASCII
// but the colon (RFC 5322 section 3.6.8).
func fieldName(name string) bool {
	if name == "" {
		return false
	}
	for i := range len(name) {
		if c := name[i]; c <= ' ' || c > '~' || c == ':' {
			return false
		}
	}
	return true
}

// ownField reports whether name is a header field that build writes, or
// that a message must not have beside its own.
func ownField(name string) bool {
	name = strings.ToLower(name)
	switch name {
	case "from", "sender", "to", "cc", "bcc", "reply-to", "subject", "date", "message-id", "mime-version":
		return true
	}
	return strings.HasPrefix(name, "content-")
}

// fold returns value folded for the field name: a CRLF and a space take the
// place of a space wherever the line would pass maxLine, so that an
// encoded word is never split; a quoted name may be folded at a space in
// it, which RFC 5322 allows; the first word goes to
// a line of its own when it does not fit after the name. A word longer
// than a line stays whole.
func fold(name, value string) string {
	var b strings.Builder
	line := len(name) + len(": ")
	for i, word := range strings.Split(value, " ") {
		switch {
		case word != "" && line > 1 && line+min(i, 1)+len(word) > maxLine:
			b.WriteString("\r\n ")
			line = 1
		case i > 0:
			b.WriteByte(' ')
			line++
		}
		b.WriteString(word)
		line += len(word)
	}
	return b.String()
}
