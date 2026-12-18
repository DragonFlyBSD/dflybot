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
