// SPDX-License-Identifier: MIT
//
// Copyright (c) 2025 Aaron LI
//
// Telegram bot to post messages.
//

// Telegram setup:
// 1. Search "@BotFather" and open a chat;
// 2. Send "/newbot" to create the bot;
// 3. Send "/mybots" and choose the created bot to edit it;
// 4. Choose "Edit Bot" and then "Edit Commands";
// 5. Send "start - Get the ChatID to start using the bot";
// 6. Search and find the created bot, or add the bot to the group;
// 7. Send "/start" to the bot to get the ChatID;
// 8. Update the config file of this program and restart.

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"text/template"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

const (
	// Shorten the poll timeout to get rid of the error (unharmful) logs:
	// "error get update, error do request for method getUpdates ...
	// unexpected EOF".
	pollTimeout = 30 * time.Second

	// Default IRC message batching settings, overridden by config.
	//
	// Inactivity delay before flushing a batch
	defaultMergeWindow = 15 // seconds
	// Maximum time a batch may be held
	defaultMergeMaxAge = 60 // seconds
	// Stay below Telegram's 4096-character limit to leave room for HTML
	// escaping and multi-byte characters.
	defaultMergeMaxLen = 4000
)

type TgBot struct {
	bot     *bot.Bot
	chats   []int64
	format  *template.Template
	batcher *tgBatcher
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func NewTgBot(
	token string,
	chats []int64,
	format *template.Template,
	mergeWindow int,
	mergeMaxAge int,
	mergeMaxLen int,
) (*TgBot, error) {
	b, err := bot.New(token,
		bot.WithHTTPClient(pollTimeout, &http.Client{
			Timeout: 2 * pollTimeout,
			Transport: &http.Transport{
				Proxy: http.ProxyFromEnvironment,
				// Disable keepalive allows the TG bot to
				// quickly reconnect after a network
				// disconnection (e.g., laptop suspend+resume);
				// otherwise, there would be multiple errors
				// logs: "context deadline exceeded
				// (Client.Timeout exceeded while awaiting
				// headers)"; which might lasts >30 minutes.
				DisableKeepAlives: true,
			},
		}),
		bot.WithMiddlewares(func(next bot.HandlerFunc) bot.HandlerFunc {
			return func(ctx context.Context, b *bot.Bot, update *models.Update) {
				if m := update.Message; m != nil {
					slog.Debug("TG bot received message",
						"from", m.From.Username, "text", m.Text)
				} else {
					slog.Debug("TG bot received update", "id", update.ID)
				}
				next(ctx, b, update)
			}
		}),
	)
	if err != nil {
		slog.Error("TG bot creation failed", "error", err)
		return nil, err
	}

	tgbot := &TgBot{
		bot:    b,
		chats:  chats,
		format: format,
	}
	tgbot.batcher = newTgBatcher(mergeWindow, mergeMaxAge, mergeMaxLen,
		tgbot.sendMessage, tgbot.measureMessage)

	b.RegisterHandler(bot.HandlerTypeMessageText, "/start", bot.MatchTypeExact,
		func(ctx context.Context, _ *bot.Bot, update *models.Update) {
			chat := update.Message.Chat.ID
			tgbot.send(ctx, &bot.SendMessageParams{
				ChatID:    chat,
				Text:      fmt.Sprintf("The Chat ID is <code>%d</code>.", chat),
				ParseMode: models.ParseModeHTML,
			})
		})
	b.RegisterHandler(bot.HandlerTypeMessageText, "/whoami", bot.MatchTypeExact,
		func(ctx context.Context, _ *bot.Bot, update *models.Update) {
			chat := update.Message.Chat.ID
			tgbot.send(ctx, &bot.SendMessageParams{
				ChatID:    chat,
				Text:      fmt.Sprintf("You are in Chat ID: <code>%d</code>.", chat),
				ParseMode: models.ParseModeHTML,
			})
		})
	b.RegisterHandler(bot.HandlerTypeMessageText, "", bot.MatchTypePrefix,
		func(ctx context.Context, _ *bot.Bot, update *models.Update) {
			m := update.Message
			if !strings.HasPrefix(m.Text, "/") {
				slog.Debug("TG bot received non-command message",
					"from", m.From.Username, "text", m.Text)
				return
			}
			tgbot.send(ctx, &bot.SendMessageParams{
				ChatID: m.Chat.ID,
				Text:   "Sorry, I don't know that command.",
				ReplyParameters: &models.ReplyParameters{
					MessageID: m.ID,
				},
			})
		})

	return tgbot, nil
}

func (b *TgBot) send(ctx context.Context, msg *bot.SendMessageParams) {
	if _, err := b.bot.SendMessage(ctx, msg); err != nil {
		slog.Error("TG bot sending failed",
			"to", msg.ChatID, "text", msg.Text, "error", err)
	}
}

func (b *TgBot) Start() {
	b.ctx, b.cancel = context.WithCancel(context.Background())
	b.batcher.Start()
	if me, err := b.bot.GetMe(b.ctx); err != nil {
		slog.Error("TG bot GetMe failed", "error", err)
		return
	} else {
		slog.Info("TG bot started", "id", me.ID, "username", me.Username)
	}

	b.wg.Add(1)
	b.bot.Start(b.ctx)

	slog.Info("TG bot polling stopped")
	b.wg.Done()
}

func (b *TgBot) Stop() {
	// Flush pending messages while the Telegram context is still valid.
	if b.batcher != nil {
		b.batcher.Stop()
	}
	if b.cancel != nil {
		b.cancel()
		b.cancel = nil
		b.ctx = nil
	}
	b.wg.Wait()
	slog.Info("TG bot stopped")
}

func (b *TgBot) Post(msg Message) {
	if !strings.HasPrefix(msg.Target, "#") {
		return // Ignore private messages.
	}

	if b.ctx == nil {
		slog.Error("TG bot called but not started")
		return
	}

	b.batcher.Add(msg)
}

func (b *TgBot) renderMessage(msg Message) string {
	text, err := renderFormat(b.format, msg)
	if err != nil {
		slog.Error("TG bot message template render failed", "error", err)
		// Fall back to the raw text so nothing is silently lost.
		return msg.Text
	}
	return text
}

// measureMessage returns the rendered Telegram text length in UTF-16 code
// units, which is a conservative upper bound for Telegram's limit because
// HTML tags and entities are included.
func (b *TgBot) measureMessage(msg Message) int {
	s := b.renderMessage(msg)
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2 // surrogate pair in UTF-16
		} else {
			n++
		}
	}
	return n
}

func (b *TgBot) sendMessage(msg Message) {
	for _, part := range b.batcher.splitMessage(msg) {
		text := b.renderMessage(part)
		for _, chatID := range b.chats {
			b.send(b.ctx, &bot.SendMessageParams{
				ChatID:    chatID,
				Text:      text,
				ParseMode: models.ParseModeHTML,
			})
		}
	}
}

// tgBatcher coalesces consecutive IRC messages from the same sender and
// channel into one Telegram message.  A single goroutine owns the pending
// batch and its timer, which keeps ordering and shutdown deterministic.
type tgBatcher struct {
	flush   func(Message)
	measure func(Message) int
	window  time.Duration
	maxAge  time.Duration
	maxLen  int

	in     chan Message
	stopCh chan struct{}
	doneCh chan struct{}

	mu      sync.Mutex
	started bool
	stopped bool
}

func newTgBatcher(
	window, maxAge, maxLen int,
	flush func(Message),
	measure func(Message) int,
) *tgBatcher {
	if window == 0 {
		window = defaultMergeWindow
	}
	if maxAge == 0 {
		maxAge = defaultMergeMaxAge
	}
	if maxLen == 0 {
		maxLen = defaultMergeMaxLen
	}
	return &tgBatcher{
		flush:   flush,
		measure: measure,
		window:  time.Duration(window) * time.Second,
		maxAge:  time.Duration(maxAge) * time.Second,
		maxLen:  maxLen,
		in:      make(chan Message, 100),
		stopCh:  make(chan struct{}),
		doneCh:  make(chan struct{}),
	}
}

func (b *tgBatcher) Start() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.started || b.stopped {
		return
	}

	b.started = true
	go b.run()
}

func (b *tgBatcher) Add(msg Message) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.started || b.stopped {
		return
	}

	// Holding mu while sending prevents Stop from closing stopCh before
	// this message is accepted.
	b.in <- msg
}

func (b *tgBatcher) Stop() {
	b.mu.Lock()
	if b.stopped {
		started := b.started
		b.mu.Unlock()
		if started {
			<-b.doneCh
		}
		return
	}

	b.stopped = true
	started := b.started
	close(b.stopCh)
	b.mu.Unlock()
	if started {
		<-b.doneCh
	}
}

func (b *tgBatcher) run() {
	defer close(b.doneCh)

	var pending *Message
	var start time.Time
	var pendingBatched bool

	timer := time.NewTimer(time.Hour)
	if !timer.Stop() {
		<-timer.C
	}
	var timerC <-chan time.Time
	defer timer.Stop()

	stopTimer := func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timerC = nil
	}
	resetTimer := func(d time.Duration) {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(d)
		timerC = timer.C
	}

	flushPending := func() {
		if pending != nil {
			b.flush(*pending)
			pending = nil
		}
		pendingBatched = false
		stopTimer()
	}

	process := func(msg Message) {
		if !b.mergeableMessage(msg) {
			flushPending()
			b.flush(msg)
			return
		}

		now := time.Now()
		if pending != nil && b.sameBatch(*pending, msg) && now.Sub(start) < b.maxAge {
			candidate := *pending
			if pendingBatched {
				candidate.Text = pending.Text + "\n" + msg.Text
			} else {
				candidate.Text = "\n" + pending.Text + "\n" + msg.Text
			}
			if b.measure(candidate) <= b.maxLen {
				*pending = candidate
				pendingBatched = true
				d := b.window
				if remaining := b.maxAge - now.Sub(start); remaining < d {
					d = remaining
				}
				resetTimer(d)
				return
			}
		}

		flushPending()
		m := msg
		pending = &m
		start = now
		d := b.window
		if d > b.maxAge {
			d = b.maxAge
		}
		resetTimer(d)
	}

	for {
		select {
		case msg := <-b.in:
			process(msg)
		case <-timerC:
			flushPending()
		case <-b.stopCh:
			// Drain messages already queued, then flush the final batch.
			for {
				select {
				case msg := <-b.in:
					process(msg)
				default:
					flushPending()
					return
				}
			}
		}
	}
}

// mergeableMessage reports whether messages can be merged with their
// predecessor.  Only plain IRC channel messages are merged; webhook
// notifications and IRC ACTION messages are sent as-is.
func (b *tgBatcher) mergeableMessage(msg Message) bool {
	return msg.Source == SourceIRC && msg.Event == "" &&
		strings.HasPrefix(msg.Target, "#")
}

func (b *tgBatcher) sameBatch(ma, mb Message) bool {
	return ma.Source == mb.Source && ma.Target == mb.Target &&
		ma.From == mb.From && ma.Event == mb.Event
}

// splitMessage splits an oversized message into parts that each fit within
// the batcher's maxLen as measured by its measure function.  Splitting happens
// on line, then rune, boundaries in the raw text before rendering, so HTML
// markup is never split.
func (b *tgBatcher) splitMessage(msg Message) []Message {
	if b.measure(msg) <= b.maxLen || msg.Text == "" {
		return []Message{msg}
	}

	makePart := func(text string) Message {
		part := msg
		part.Text = text
		return part
	}
	fits := func(text string) bool {
		return b.measure(makePart(text)) <= b.maxLen
	}

	var parts []Message
	var cur strings.Builder
	flushCur := func() {
		if cur.Len() > 0 {
			parts = append(parts, makePart(cur.String()))
			cur.Reset()
		}
	}

	for _, line := range strings.SplitAfter(msg.Text, "\n") {
		if line == "" {
			continue
		}
		if fits(cur.String() + line) {
			cur.WriteString(line)
			continue
		}
		flushCur()
		if fits(line) {
			cur.WriteString(line)
			continue
		}

		// A single line is too large; split it at rune boundaries.
		runes := []rune(line)
		for len(runes) > 0 {
			best := 1
			if fits(string(runes[:1])) {
				lo, hi := 2, len(runes)
				for lo <= hi {
					mid := (lo + hi) / 2
					if fits(string(runes[:mid])) {
						best = mid
						lo = mid + 1
					} else {
						hi = mid - 1
					}
				}
			}
			parts = append(parts, makePart(string(runes[:best])))
			runes = runes[best:]
		}
	}
	flushCur()

	if len(parts) == 0 {
		return []Message{msg}
	}
	return parts
}
