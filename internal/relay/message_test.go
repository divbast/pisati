// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package relay_test

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/relay"
	"github.com/pisati-platform/pisati/internal/relay/relaytest"
)

// TestRelaySendsMIME: the message that arrives carries the header fields
// every message has and its envelope's own, the Message-ID given and one
// To; its text part is format=flowed and comes first, its HTML part
// second, and both read back as they were given. A message without HTML
// is one text part.
func TestRelaySendsMIME(t *testing.T) {
	ca := relaytest.NewCA(t, "127.0.0.1")
	s := startRelay(t, relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert})
	r := newRelay(t, options(t, s, config.SecurityTLS, ca))
	to := address(t, "reader@example.org")
	// A title that List-Id writes as several encoded words, so that its
	// line is folded.
	title := "笔记与随想：一个关于咖啡馆的博客"
	html := "<p>A first paragraph.</p>\n<p><a href=\"https://blog.example/post\">Read it</a></p>\n"
	alt := message(t, title, to, html)
	plain := message(t, "Notes", to, "")
	c, err := r.Open(t.Context())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for _, m := range []relay.Message{alt, plain} {
		if err := c.Send(t.Context(), m); err != nil {
			t.Fatalf("Send: %v", err)
		}
	}
	if err := c.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	got := s.Messages()
	if len(got) != 2 {
		t.Fatalf("the relay accepted %d messages, want 2", len(got))
	}

	msg := readMessage(t, got[0].Raw)
	checkHeaders(t, msg.Header, alt, title)
	checkFolded(t, got[0].Raw)
	mt, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/alternative" {
		t.Fatalf("Content-Type = %q, want multipart/alternative", msg.Header.Get("Content-Type"))
	}
	parts := multipart.NewReader(msg.Body, params["boundary"])
	text := nextPart(t, parts)
	checkFlowed(t, text.header, text.body, alt.Flowed)
	h := nextPart(t, parts)
	if mt, params, err := mime.ParseMediaType(h.header.Get("Content-Type")); err != nil || mt != "text/html" ||
		!strings.EqualFold(params["charset"], "utf-8") {
		t.Errorf("the second part is %q, want text/html; charset=utf-8", h.header.Get("Content-Type"))
	}
	if h.body != html {
		t.Errorf("the HTML part reads %q, want %q", h.body, html)
	}
	if _, err := parts.NextPart(); !errors.Is(err, io.EOF) {
		t.Errorf("a third part, or %v, want two parts", err)
	}

	msg = readMessage(t, got[1].Raw)
	checkHeaders(t, msg.Header, plain, "Notes")
	body, err := io.ReadAll(msg.Body)
	if err != nil {
		t.Fatal(err)
	}
	checkFlowed(t, textproto.MIMEHeader(msg.Header), decodeQP(t, msg.Header.Get("Content-Transfer-Encoding"), body), plain.Flowed)
}

// readMessage parses raw as a message.
func readMessage(t *testing.T, raw []byte) *netmail.Message {
	t.Helper()
	msg, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	return msg
}

// checkHeaders checks that h holds the fields every message has, with m's
// values, and m's envelope's own, from a sender named title.
func checkHeaders(t *testing.T, h netmail.Header, m relay.Message, title string) {
	t.Helper()
	var dec mime.WordDecoder
	from, err := netmail.ParseAddress(h.Get("From"))
	if err != nil || from.Name != title || from.Address != "noreply@blog.example" {
		t.Errorf("From = %q (%v), want %q <noreply@blog.example>", h.Get("From"), err, title)
	}
	if tos := h["To"]; len(tos) != 1 || tos[0] != "<reader@example.org>" {
		t.Errorf("To = %q, want one: <reader@example.org>", tos)
	}
	if subject, err := dec.DecodeHeader(h.Get("Subject")); err != nil || subject != m.Subject {
		t.Errorf("Subject decodes to %q (%v), want %q", subject, err, m.Subject)
	}
	if date, err := h.Date(); err != nil || !date.Equal(m.Date) {
		t.Errorf("Date = %q (%v), want %v", h.Get("Date"), err, m.Date)
	}
	if got := h.Get("Message-ID"); got != m.MessageID {
		t.Errorf("Message-ID = %q, want %q", got, m.MessageID)
	}
	if got := h.Get("MIME-Version"); got != "1.0" {
		t.Errorf("MIME-Version = %q, want 1.0", got)
	}
	for _, f := range m.Envelope.Headers {
		if got := strings.ReplaceAll(h.Get(f.Name), "\r\n", ""); got != f.Value {
			t.Errorf("%s = %q, want %q", f.Name, got, f.Value)
		}
	}
	if len(m.Envelope.Headers) != 3 {
		t.Errorf("the test message has %d header fields of its own, want the 3 list fields", len(m.Envelope.Headers))
	}
	for _, name := range []string{"User-Agent", "X-Mailer", "Precedence", "Reply-To"} {
		if v, ok := h[name]; ok {
			t.Errorf("the message has %s: %q, which it should not", name, v)
		}
	}
}

// checkFolded checks that no header line of raw passes 78 characters.
func checkFolded(t *testing.T, raw []byte) {
	t.Helper()
	head, _, _ := bytes.Cut(raw, []byte("\r\n\r\n"))
	for line := range strings.SplitSeq(string(head), "\r\n") {
		if len(line) > 78 {
			t.Errorf("a header line is %d characters, want at most 78: %q", len(line), line)
		}
	}
}

// part is one part of a multipart body, decoded.
type part struct {
	header textproto.MIMEHeader
	body   string
}

// nextPart returns the next part of r, its body decoded.
func nextPart(t *testing.T, r *multipart.Reader) part {
	t.Helper()
	p, err := r.NextRawPart()
	if err != nil {
		t.Fatalf("NextRawPart: %v", err)
	}
	raw, err := io.ReadAll(p)
	if err != nil {
		t.Fatal(err)
	}
	return part{header: p.Header, body: decodeQP(t, p.Header.Get("Content-Transfer-Encoding"), raw)}
}

// decodeQP returns body decoded from quoted-printable, which cte must
// name, with its CRLFs read as LFs.
func decodeQP(t *testing.T, cte string, body []byte) string {
	t.Helper()
	if !strings.EqualFold(cte, "quoted-printable") {
		t.Fatalf("Content-Transfer-Encoding = %q, want quoted-printable", cte)
	}
	var out strings.Builder
	r := bufio.NewReader(quotedprintable.NewReader(bytes.NewReader(body)))
	if _, err := io.Copy(&out, r); err != nil {
		t.Fatalf("decode quoted-printable: %v", err)
	}
	return strings.ReplaceAll(out.String(), "\r\n", "\n")
}

// checkFlowed checks that a part with header h and decoded body is the
// format=flowed text want, in UTF-8.
func checkFlowed(t *testing.T, h textproto.MIMEHeader, body, want string) {
	t.Helper()
	mt, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil || mt != "text/plain" || params["format"] != "flowed" || params["delsp"] != "no" ||
		!strings.EqualFold(params["charset"], "utf-8") {
		t.Errorf("the text part is %q, want text/plain; charset=utf-8; format=flowed; delsp=no", h.Get("Content-Type"))
	}
	if body != want {
		t.Errorf("the text part reads %q, want %q", body, want)
	}
}

// TestRefusalStages: a refusal at RCPT TO, at the end of DATA, and a
// temporary one each come back as a *RefusalError at their stage, with the
// relay's codes and text; the connection then takes the next message.
func TestRefusalStages(t *testing.T) {
	ca := relaytest.NewCA(t, "127.0.0.1")
	s := startRelay(t, relaytest.Config{
		Security: relaytest.StartTLS, Cert: ca.Cert,
		Rcpt: map[string]relaytest.Reply{
			"gone@example.org":  {Code: 550, Enhanced: [3]int{5, 1, 1}, Text: "No such user here"},
			"later@example.org": {Code: 451, Enhanced: [3]int{4, 3, 0}, Text: "Try again later"},
			"bare@example.org":  {Code: 550, Text: "Refused"},
		},
		Data: map[string]relaytest.Reply{
			"spam@example.org": {Code: 554, Enhanced: [3]int{5, 7, 1}, Text: "Message refused"},
			"full@example.org": {Code: 552, Enhanced: [3]int{5, 2, 2}, Text: "Mailbox full"},
		},
	})
	r := newRelay(t, options(t, s, config.SecurityStartTLS, ca))
	c, err := r.Open(t.Context())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for _, w := range []struct {
		to       string
		stage    mail.Stage
		code     int
		enhanced string
		text     string
		class    mailkit.Class
	}{
		{to: "gone@example.org", stage: mail.StageRcpt, code: 550, enhanced: "5.1.1", text: "No such user here", class: mailkit.ClassPermanent},
		{to: "spam@example.org", stage: mail.StageData, code: 554, enhanced: "5.7.1", text: "Message refused", class: mailkit.ClassPermanent},
		{to: "later@example.org", stage: mail.StageRcpt, code: 451, enhanced: "4.3.0", text: "Try again later", class: mailkit.ClassTemporary},
		{to: "full@example.org", stage: mail.StageData, code: 552, enhanced: "5.2.2", text: "Mailbox full", class: mailkit.ClassTemporary},
		{to: "bare@example.org", stage: mail.StageRcpt, code: 550, text: "Refused", class: mailkit.ClassPermanent},
	} {
		err := c.Send(t.Context(), message(t, "Notes", address(t, w.to), ""))
		refusal, ok := errors.AsType[*relay.RefusalError](err)
		if !ok {
			t.Errorf("Send to %s: %v, want a *RefusalError", w.to, err)
			continue
		}
		if refusal.Stage != w.stage || refusal.Reply.Code != w.code || refusal.Reply.Enhanced != w.enhanced ||
			refusal.Text != w.text || refusal.Reply.Class() != w.class {
			t.Errorf("Send to %s: %+v (class %v), want stage %v, %d %q %q, class %v",
				w.to, *refusal, refusal.Reply.Class(), w.stage, w.code, w.enhanced, w.text, w.class)
		}
		if strings.Contains(refusal.Error(), w.to) || strings.Contains(refusal.Error(), w.text) {
			t.Errorf("the refusal's text %q holds the address or the relay's text", refusal.Error())
		}
	}
	if err := c.Send(t.Context(), message(t, "Notes", address(t, "reader@example.org"), "")); err != nil {
		t.Errorf("Send after the refusals: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if got := s.Messages(); len(got) != 1 || len(got[0].To) != 1 || got[0].To[0] != "reader@example.org" {
		t.Errorf("the relay accepted %d messages, want the last one alone", len(got))
	}
}

// TestSMTPUTF8: an address whose local part is not ASCII is sent with
// SMTPUTF8 to a relay that offers it, and arrives with that To; to a relay
// that does not, Send gives ErrNoSMTPUTF8 and starts no transaction.
func TestSMTPUTF8(t *testing.T) {
	ca := relaytest.NewCA(t, "127.0.0.1")
	to := address(t, "jöran@x.org")
	for _, offered := range []bool{true, false} {
		s := startRelay(t, relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert, SMTPUTF8: offered})
		r := newRelay(t, options(t, s, config.SecurityTLS, ca))
		c, err := r.Open(t.Context())
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if c.SMTPUTF8() != offered {
			t.Errorf("SMTPUTF8() = %v, want %v", c.SMTPUTF8(), offered)
		}
		err = c.Send(t.Context(), message(t, "Notes", to, ""))
		if closeErr := c.Close(); closeErr != nil {
			t.Errorf("Close: %v", closeErr)
		}
		if !offered {
			if !errors.Is(err, relay.ErrNoSMTPUTF8) || s.Mails() != 0 {
				t.Errorf("without SMTPUTF8: %v and %d transactions, want ErrNoSMTPUTF8 and none", err, s.Mails())
			}
			continue
		}
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		got := s.Messages()
		if len(got) != 1 || !got[0].SMTPUTF8 || len(got[0].To) != 1 || got[0].To[0] != to.String() {
			t.Fatalf("the relay accepted %+v, want one message to %s with SMTPUTF8", got, to)
		}
		if tos := readMessage(t, got[0].Raw).Header["To"]; len(tos) != 1 || tos[0] != "<"+to.String()+">" {
			t.Errorf("To = %q, want <%s>", tos, to)
		}
	}
}

// TestSendRefusesUnfitMessage: a message without a date, with a
// Message-ID that is not one, or with a line break in a header field is
// refused before anything is sent.
func TestSendRefusesUnfitMessage(t *testing.T) {
	ca := relaytest.NewCA(t, "127.0.0.1")
	s := startRelay(t, relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert})
	r := newRelay(t, options(t, s, config.SecurityTLS, ca))
	c, err := r.Open(t.Context())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	to := address(t, "reader@example.org")
	for name, change := range map[string]func(*relay.Message){
		"no date":           func(m *relay.Message) { m.Date = time.Time{} },
		"no Message-ID":     func(m *relay.Message) { m.MessageID = "" },
		"bare Message-ID":   func(m *relay.Message) { m.MessageID = "abc@blog.example" },
		"subject with CRLF": func(m *relay.Message) { m.Subject = "Hi\r\nBcc: x@example.org" },
		"header with LF": func(m *relay.Message) {
			m.Envelope.Headers = []mail.Header{{Name: "List-Id", Value: "a\nBcc: x@example.org"}}
		},
		"header name with colon": func(m *relay.Message) { m.Envelope.Headers = []mail.Header{{Name: "Bcc:", Value: "x"}} },
		"a Bcc of its own": func(m *relay.Message) {
			m.Envelope.Headers = []mail.Header{{Name: "Bcc", Value: "x@example.org"}}
		},
		"a content type of its own": func(m *relay.Message) {
			m.Envelope.Headers = []mail.Header{{Name: "content-type", Value: "text/html"}}
		},
		"no recipient": func(m *relay.Message) { m.Envelope.To = mailkit.Address{} },
	} {
		m := message(t, "Notes", to, "")
		change(&m)
		if err := c.Send(t.Context(), m); !errors.Is(err, relay.ErrMessage) {
			t.Errorf("Send with %s: %v, want ErrMessage", name, err)
		}
	}
	if err := c.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if s.Mails() != 0 {
		t.Errorf("the relay saw %d transactions, want none", s.Mails())
	}
}

// TestSendEncodesLookalikes: a subject and a sender's name that look like
// RFC 2047 encoded words are encoded, so that a mail client shows them as
// they were written.
func TestSendEncodesLookalikes(t *testing.T) {
	const title = "=?utf-8?q?Other?="
	ca := relaytest.NewCA(t, "127.0.0.1")
	s := startRelay(t, relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert})
	c, err := newRelay(t, options(t, s, config.SecurityTLS, ca)).Open(t.Context())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	m := message(t, title, address(t, "reader@example.org"), "")
	m.Subject = title
	if err := errors.Join(c.Send(t.Context(), m), c.Close()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	got := s.Messages()
	if len(got) != 1 {
		t.Fatalf("the relay accepted %d messages, want 1", len(got))
	}
	h := readMessage(t, got[0].Raw).Header
	dec := new(mime.WordDecoder)
	raw := h.Get("Subject")
	if subject, err := dec.DecodeHeader(raw); err != nil || subject != title || strings.Contains(raw, title) {
		t.Errorf("Subject = %q, which decodes to %q (%v), want it encoded, and to decode to %q", raw, subject, err, title)
	}
	from := h["From"]
	if len(from) != 1 {
		t.Fatalf("From = %q, want one", from)
	}
	if a, err := (&netmail.AddressParser{WordDecoder: dec}).Parse(from[0]); err != nil || a.Name != title ||
		a.Address != "noreply@blog.example" {
		t.Errorf("From = %q, which reads as %v (%v), want the name %q", from[0], a, err, title)
	}
}
