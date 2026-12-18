// SPDX-License-Identifier: MIT
//
// Copyright (c) 2026 Aaron LI
//
// Tests for IRC message handling helpers.
//

package main

import "testing"

func TestStripBotAddress(t *testing.T) {
	tests := []struct {
		name string
		me   string
		raw  string
		want string
	}{
		{
			name: "no mention",
			me:   "dflybot",
			raw:  "  if (a &&",
			want: "  if (a &&",
		},
		{
			name: "space delimiter",
			me:   "dflybot",
			raw:  "dflybot hello",
			want: "hello",
		},
		{
			name: "colon delimiter",
			me:   "dflybot",
			raw:  "dflybot:hello",
			want: "hello",
		},
		{
			name: "comma delimiter",
			me:   "dflybot",
			raw:  "dflybot,hello",
			want: "hello",
		},
		{
			name: "at prefix",
			me:   "dflybot",
			raw:  "@dflybot hello",
			want: "hello",
		},
		{
			name: "leading space",
			me:   "dflybot",
			raw:  "  dflybot hello",
			want: "hello",
		},
		{
			name: "preserve rest whitespace",
			me:   "dflybot",
			raw:  "dflybot:     if (a &&   ",
			want: "     if (a &&   ",
		},
		{
			name: "partial nick",
			me:   "dflybot",
			raw:  "dflybotx: hello",
			want: "dflybotx: hello",
		},
		{
			name: "missing delimiter",
			me:   "dflybot",
			raw:  "dflybot",
			want: "dflybot",
		},
		{
			name: "invalid delimiter",
			me:   "dflybot",
			raw:  "dflybot! hello",
			want: "dflybot! hello",
		},
		{
			name: "empty nick",
			me:   "",
			raw:  "dflybot: hello",
			want: "dflybot: hello",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stripBotAddress(tt.me, tt.raw); got != tt.want {
				t.Errorf("stripBotAddress(%q, %q) = %q, want %q",
					tt.me, tt.raw, got, tt.want)
			}
		})
	}
}

func TestSplitChannelArg(t *testing.T) {
	b := &IrcBot{}
	tests := []struct {
		name        string
		arg         string
		wantChannel string
		wantRest    string
		wantOK      bool
	}{
		{name: "empty", arg: ""},
		{name: "no channel", arg: "nick", wantRest: "nick"},
		{name: "channel and nick", arg: "#chan nick",
			wantChannel: "#chan", wantRest: "nick", wantOK: true},
		{name: "channel only", arg: "#chan",
			wantChannel: "#chan", wantOK: true},
		{name: "extra spaces", arg: "  #chan   nick  ",
			wantChannel: "#chan", wantRest: "nick", wantOK: true},
		{name: "rest with spaces", arg: "#chan a b",
			wantChannel: "#chan", wantRest: "a b", wantOK: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			channel, rest, ok := b.splitChannelArg(tt.arg)
			if channel != tt.wantChannel || rest != tt.wantRest || ok != tt.wantOK {
				t.Errorf("splitChannelArg(%q) = (%q, %q, %v), want (%q, %q, %v)",
					tt.arg, channel, rest, ok,
					tt.wantChannel, tt.wantRest, tt.wantOK)
			}
		})
	}
}

func TestJoinedChannel(t *testing.T) {
	b := &IrcBot{
		members: map[string]map[string]struct{}{
			"#dragonflybsd": nil,
		},
	}

	if ch, ok := b.joinedChannel("#dragonflybsd"); !ok || ch != "#dragonflybsd" {
		t.Errorf("joinedChannel(#dragonflybsd) = (%q, %v), want (#dragonflybsd, true)", ch, ok)
	}
	if ch, ok := b.joinedChannel("#DragonFlyBSD"); !ok || ch != "#dragonflybsd" {
		t.Errorf("joinedChannel(#DragonFlyBSD) = (%q, %v), want (#dragonflybsd, true)", ch, ok)
	}
	if _, ok := b.joinedChannel("#other"); ok {
		t.Errorf("joinedChannel(#other) succeeded, want false")
	}
	if _, ok := b.joinedChannel("dragonflybsd"); ok {
		t.Errorf("joinedChannel(dragonflybsd) succeeded, want false")
	}
}
