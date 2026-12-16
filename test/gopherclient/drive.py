# SPDX-License-Identifier: AGPL-3.0-only
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

"""Reads a Pisati site with the University of Minnesota's Gopher client.

Usage: drive.py HOST PORT BLOG CONTACT

It opens the top menu, the blog BLOG, a post, the blog's tags and a search,
shows an item's attributes, which hold CONTACT, and opens an address with
nothing at it. Every wait is for text on the screen, never for time alone.
On the first step that fails it prints the step's name and the screen, and
exits 1.
"""

import re
import sys
import time

import pexpect

host, port, blog, contact = sys.argv[1:5]

# What the site shows, as the approved visitor text words it.
TOP_LINKS = ("Visit this site on the web", "Search all blogs", "Blogs")
BLOG_LINKS = ("Archive", "Tags", "Search this blog", "Read this blog on the web")
POST = "The Lighthouse Keeper"
NOT_FOUND = "There is nothing at this address."
WORD = "keeper"
TAG = "harbour"

ENV = {"TERM": "vt100", "LANG": "C.UTF-8", "HOME": "/tmp", "PATH": "/usr/bin:/bin:/usr/games", "PAGER": "cat"}
ESCAPES = re.compile(r"\x1b\[[0-9;?]*[A-Za-z]|\x1b[()][0-9A-Za-z]|\x1b[=>]|[\x08\x0f]")
CLEAR = "\x1b[H\x1b[J"
WAIT = 60


def screen(raw):
    """Returns what the client drew last, without its control sequences."""
    raw = raw.rsplit(CLEAR, 1)[-1]
    return ESCAPES.sub(" ", raw).replace("\r", "\n")


def fail(step, why, seen=""):
    print(f"FAIL {step}: {why}")
    if seen:
        print("the screen:\n" + seen)
    sys.exit(1)


def start(*args):
    return pexpect.spawn("gopher", list(args), env=ENV, encoding="utf-8", codec_errors="replace",
                         dimensions=(40, 100), timeout=WAIT)


def wait_for(c, step, *patterns):
    """Waits for each pattern in turn and returns what the client drew up to
    the last, without the control sequences."""
    raw = ""
    for pattern in patterns:
        try:
            c.expect(pattern)
        except pexpect.TIMEOUT:
            fail(step, f"no {pattern!r} within {WAIT} s", screen(raw + (c.before or "")))
        except pexpect.EOF:
            fail(step, f"the client ended before {pattern!r}", screen(raw + (c.before or "")))
        raw += c.before + c.after
    return screen(raw)


def needs(step, seen, *texts):
    for text in texts:
        if text not in seen:
            fail(step, f"{text!r} is not shown", seen)


def drain(c):
    """Returns what the client has drawn, once it has been quiet for a moment."""
    raw = ""
    while True:
        try:
            raw += c.read_nonblocking(65536, 0.7)
        except pexpect.TIMEOUT:
            return raw
        except pexpect.EOF:
            fail("reading the client", "the client ended", screen(raw))


def show(c, step, *texts):
    """Has the client draw its screen again, until it shows every one of
    texts, and returns it. The client draws only what changed, so a screen
    read from its output as it comes would lack the lines it kept."""
    seen = ""
    deadline = time.monotonic() + WAIT
    while time.monotonic() < deadline:
        c.send("\x0c")
        seen = screen(drain(c))
        if all(text in seen for text in texts):
            return seen
    missing = [text for text in texts if text not in seen]
    fail(step, f"{missing!r} not shown within {WAIT} s", seen)


def choose(c, step, seen, label):
    """Opens the item of the menu seen that is named label."""
    found = re.search(r"\[(\d+)\]\s+(?:\d{4}-\d{2}-\d{2}\s+)?" + re.escape(label), seen)
    if not found:
        fail(step, f"no item named {label!r}", seen)
    c.send(found.group(1))
    wait_for(c, step, "number")
    c.send("\r")


def back(c, step, *texts):
    c.send("u")
    return show(c, step, *texts)


# The client stops at "Press RETURN to continue" the first time it runs in
# a home directory.
c = start("-p", "", host, port)
wait_for(c, "first run", "RETURN")
c.send("\r")

seen = show(c, "the top menu", *TOP_LINKS, blog)
print("ok the top menu")

choose(c, "the blog", seen, blog)
blog_menu = show(c, "the blog's menu", *BLOG_LINKS, POST)
print("ok the blog's menu")

choose(c, "the tags", blog_menu, "Tags")
show(c, "the tags", TAG)
print("ok the tags")
back(c, "back from the tags", *BLOG_LINKS)

choose(c, "the search", blog_menu, "Search this blog")
wait_for(c, "the search", "Words")
c.send(WORD + "\r")
show(c, "the search's results", POST)
print("ok the search")
back(c, "back from the search", *BLOG_LINKS)

choose(c, "the post", blog_menu, POST)
wait_for(c, "the post", "Café", "海")
print("ok the post, with its accent and its Han character")
c.send("u")
show(c, "back from the post", *BLOG_LINKS)

# The cursor is on the post again, and = shows its attributes.
c.send("=")
wait_for(c, "the post's attributes", re.escape(contact))
print("ok the post's attributes, with the contact")
c.close(force=True)

# An address with nothing at it.
c = start("-p", "/" + blog + "/no-such-post", host, port)
wait_for(c, "the address with nothing at it", re.escape(NOT_FOUND))
print("ok the address with nothing at it")
c.close(force=True)
