// SPDX-License-Identifier: MIT
//
// Copyright (c) 2026 Aaron LI
//
// Tests for Telegram message batching and splitting.
//

package main

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func recvFlushed(t *testing.T, ch <-chan Message) Message {
	t.Helper()
	select {
	case msg := <-ch:
		return msg
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for flushed message")
		return Message{}
	}
}

func TestTgBatcherMerge(t *testing.T) {
	flushed := make(chan Message, 10)
	b := newTgBatcher(1, 1, 1000,
		func(msg Message) { flushed <- msg },
		func(msg Message) int { return len(msg.Text) })
	b.window = 40 * time.Millisecond
	b.Start()
	b.Add(msgOf("irc", "#chan", "alice", "", "if (a &&"))
	b.Add(msgOf("irc", "#chan", "alice", "", "    b) {"))
	b.Add(msgOf("irc", "#chan", "alice", "", "}"))

	got := recvFlushed(t, flushed)
	want := "\nif (a &&\n    b) {\n}"
	if got.Text != want {
		t.Errorf("merged text = %q, want %q", got.Text, want)
	}
	if got.From != "alice" || got.Target != "#chan" {
		t.Errorf("merged metadata = %q/%q, want alice/#chan", got.From, got.Target)
	}

	b.Stop()
	select {
	case msg := <-flushed:
		t.Errorf("unexpected extra flushed message: %q", msg.Text)
	default:
	}
}

func TestTgBatcherFlushOnChange(t *testing.T) {
	flushed := make(chan Message, 10)
	b := newTgBatcher(1, 1, 1000,
		func(msg Message) { flushed <- msg },
		func(msg Message) int { return len(msg.Text) })
	b.window = 200 * time.Millisecond
	b.Start()
	b.Add(msgOf("irc", "#chan", "alice", "", "a1"))
	b.Add(msgOf("irc", "#chan", "bob", "", "b1"))
	b.Add(msgOf("irc", "#chan", "alice", "", "a2"))
	b.Stop()

	want := []string{"a1", "b1", "a2"}
	for _, w := range want {
		got := recvFlushed(t, flushed)
		if got.Text != w {
			t.Errorf("flushed text = %q, want %q", got.Text, w)
		}
	}
}

func TestTgBatcherNonMergeable(t *testing.T) {
	flushed := make(chan Message, 10)
	b := newTgBatcher(1, 2, 1000,
		func(msg Message) { flushed <- msg },
		func(msg Message) int { return len(msg.Text) })
	b.Start()
	b.Add(msgOf("irc", "#chan", "alice", "", "irc1"))
	b.Add(msgOf("webhook", "#chan", "git-monitor", "", "hook"))
	b.Add(msgOf("irc", "#chan", "alice", "ACTION", "waves"))
	b.Add(msgOf("irc", "#chan", "alice", "", "irc2"))
	b.Stop()

	want := []string{"irc1", "hook", "waves", "irc2"}
	for _, w := range want {
		got := recvFlushed(t, flushed)
		if got.Text != w {
			t.Errorf("flushed text = %q, want %q", got.Text, w)
		}
	}
}

func TestTgBatcherSizeLimit(t *testing.T) {
	flushed := make(chan Message, 10)
	b := newTgBatcher(1, 2, 5,
		func(msg Message) { flushed <- msg },
		func(msg Message) int { return len(msg.Text) })
	b.Start()
	b.Add(msgOf("irc", "#chan", "alice", "", "abc"))
	b.Add(msgOf("irc", "#chan", "alice", "", "def"))
	b.Add(msgOf("irc", "#chan", "alice", "", "gh"))
	b.Stop()

	want := []string{"abc", "def", "gh"}
	for _, w := range want {
		got := recvFlushed(t, flushed)
		if got.Text != w {
			t.Errorf("flushed text = %q, want %q", got.Text, w)
		}
	}
}

func TestTgBatcherMaxAge(t *testing.T) {
	flushed := make(chan Message, 10)
	b := newTgBatcher(1, 1, 1000,
		func(msg Message) { flushed <- msg },
		func(msg Message) int { return len(msg.Text) })
	b.maxAge = 30 * time.Millisecond
	b.Start()
	b.Add(msgOf("irc", "#chan", "alice", "", "hello"))

	got := recvFlushed(t, flushed)
	if got.Text != "hello" {
		t.Errorf("flushed text = %q, want hello", got.Text)
	}
	b.Stop()
}

func TestTgBatcherStopFlushes(t *testing.T) {
	flushed := make(chan Message, 10)
	b := newTgBatcher(3600, 2*3600, 1000,
		func(msg Message) { flushed <- msg },
		func(msg Message) int { return len(msg.Text) })
	b.Start()
	b.Add(msgOf("irc", "#chan", "alice", "", "pending"))
	b.Stop()

	got := recvFlushed(t, flushed)
	if got.Text != "pending" {
		t.Errorf("flushed text = %q, want pending", got.Text)
	}
}

func TestSplitTelegramMessage(t *testing.T) {
	tpl, err := parseFormat("telegram", "")
	if err != nil {
		t.Fatal(err)
	}
	tg := &TgBot{format: tpl}
	batcher := newTgBatcher(0, 0, 0, func(Message) {}, tg.measureMessage)

	msg := msgOf("irc", "#chan", "alice", "",
		"if (a < b &&\n    x++;\n}\n")
	msg.Text = strings.Repeat(msg.Text, 300)

	checkSplit := func(msg Message) {
		t.Helper()
		parts := batcher.splitMessage(msg)
		if len(parts) < 2 {
			t.Fatalf("expected message to be split, got %d part(s)", len(parts))
		}
		var joined strings.Builder
		for i, part := range parts {
			if !utf8.ValidString(part.Text) {
				t.Errorf("part %d contains invalid UTF-8", i)
			}
			if got := tg.measureMessage(part); got > defaultMergeMaxLen {
				t.Errorf("part %d rendered len = %d, want <= %d",
					i, got, defaultMergeMaxLen)
			}
			if part.From != msg.From || part.Target != msg.Target {
				t.Errorf("part %d changed message metadata", i)
			}
			joined.WriteString(part.Text)
		}
		if joined.String() != msg.Text {
			t.Errorf("split parts do not preserve original text")
		}
	}

	checkSplit(msg)

	longLine := msgOf("irc", "#chan", "alice", "", strings.Repeat("é<&", 2000))
	checkSplit(longLine)
}
