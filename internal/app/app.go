package app

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"strings"
	"sync"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"github.com/carlosedm10/raspberry_telegram_go_bot/internal/config"
	"github.com/carlosedm10/raspberry_telegram_go_bot/internal/makefile"
	"github.com/carlosedm10/raspberry_telegram_go_bot/internal/telegramfmt"
	"github.com/carlosedm10/raspberry_telegram_go_bot/internal/torrent"
	"github.com/carlosedm10/raspberry_telegram_go_bot/internal/transmission"
)

type App struct {
	cfg config.Config

	makeTargets map[string]struct{}

	tx *transmission.Client

	mu          sync.Mutex
	userState   map[int64]*state
	globalExec  sync.Mutex
}

type stateKind string

const (
	stateNone         stateKind = ""
	stateConfirmMake  stateKind = "confirm_make"
	stateTorrentLink  stateKind = "torrent_link"
	stateTorrentDest  stateKind = "torrent_dest"
	stateTorrentConf  stateKind = "torrent_confirm"
)

type state struct {
	Kind      stateKind
	ExpiresAt time.Time

	// make
	MakeTarget string

	// torrent
	TorrentLink      string
	TorrentIsMagnet  bool
	TorrentDestName  string
	TorrentDestPath  string
	TorrentAddedID   *int64 // only for magnets we add paused to fetch metadata
	TorrentName      string
	TorrentTotalSize int64
}

func New(cfg config.Config) (*App, error) {
	phony, err := makefile.ParsePhonyTargets(cfg.MakefilePath)
	if err != nil {
		return nil, err
	}
	targets := make(map[string]struct{}, len(phony))
	for _, t := range phony {
		targets[t] = struct{}{}
	}

	tx := transmission.New(transmission.Config{
		URL:      cfg.TransmissionURL,
		Username: cfg.TransmissionUser,
		Password: cfg.TransmissionPass,
	})

	return &App{
		cfg:         cfg,
		makeTargets: targets,
		tx:          tx,
		userState:   map[int64]*state{},
	}, nil
}

func (a *App) HandleUpdate(bot *tgbotapi.BotAPI, upd tgbotapi.Update) {
	if upd.Message == nil {
		return
	}

	msg := upd.Message
	chat := msg.Chat
	user := msg.From
	if user == nil || chat == nil {
		return
	}

	if a.cfg.LogUpdates {
		a.logf("recv: chat_id=%d chat_type=%s from_id=%d from_username=%s text=%q",
			chat.ID,
			chat.Type,
			user.ID,
			user.UserName,
			sanitizeForLog(msg.Text, a.cfg.LogUpdatesFull),
		)
	}

	if a.cfg.PrivateChatOnly && !chat.IsPrivate() {
		a.logf("reject: not private chat (chat_type=%s chat_id=%d)", chat.Type, chat.ID)
		return
	}

	if _, ok := a.cfg.AllowedUserIDs[user.ID]; !ok {
		a.logf("reject: user not allowlisted (from_id=%d)", user.ID)
		return
	}

	text := strings.TrimSpace(msg.Text)
	if text == "" {
		return
	}

	// /help
	if strings.HasPrefix(text, "/start") || strings.HasPrefix(text, "/help") {
		a.logf("handle: help")
		a.replyWithHelpTorrentMenu(bot, chat.ID, helpText())
		return
	}
	if strings.HasPrefix(text, "/cancel") {
		a.logf("handle: cancel")
		a.clearState(user.ID)
		a.reply(bot, chat.ID, "Cancelled.")
		return
	}

	// Handle confirmations / stateful flows first
	if a.handleState(bot, chat.ID, user.ID, text) {
		return
	}

	// Commands
	if strings.HasPrefix(text, "/make") {
		a.logf("handle: make")
		target := strings.TrimSpace(strings.TrimPrefix(text, "/make"))
		target = strings.TrimLeft(target, " ")
		target = strings.TrimSpace(target)
		target = strings.ReplaceAll(target, "_", "-")

		if target == "" {
			a.reply(bot, chat.ID, "Usage: /make <target>")
			return
		}
		if _, ok := a.makeTargets[target]; !ok {
			a.logf("make: unknown target=%q", target)
			a.reply(bot, chat.ID, "Unknown or not allowed target: "+target)
			return
		}

		if needsConfirm(target) {
			a.logf("make: needs confirm target=%q", target)
			a.setState(user.ID, &state{
				Kind:       stateConfirmMake,
				ExpiresAt:  time.Now().Add(45 * time.Second),
				MakeTarget: target,
			})
			a.replyMarkdown(bot, chat.ID, fmt.Sprintf("⚠️ This will run `%s`.\nReply `CONFIRM %s` within 45s, or /cancel.", target, target))
			return
		}

		a.runMake(bot, chat.ID, target)
		return
	}

	if strings.HasPrefix(text, "/torrent") {
		a.logf("handle: torrent start")
		a.setState(user.ID, &state{
			Kind:      stateTorrentLink,
			ExpiresAt: time.Now().Add(3 * time.Minute),
		})
		a.reply(bot, chat.ID, "Send the magnet link or .torrent URL. (Or /cancel)")
		return
	}

	a.replyWithHelpTorrentMenu(bot, chat.ID, "Unknown command. Try /help")
}

func (a *App) handleState(bot *tgbotapi.BotAPI, chatID int64, userID int64, text string) bool {
	st := a.getState(userID)
	if st == nil || st.Kind == stateNone {
		// allow confirm even without state for safety
		return false
	}

	if !st.ExpiresAt.IsZero() && time.Now().After(st.ExpiresAt) {
		a.clearState(userID)
		a.reply(bot, chatID, "Timed out. Start again.")
		return true
	}

	switch st.Kind {
	case stateConfirmMake:
		if strings.HasPrefix(strings.ToUpper(text), "CONFIRM") {
			rest := strings.TrimSpace(text[len("CONFIRM"):])
			rest = strings.ReplaceAll(rest, "_", "-")
			rest = strings.TrimSpace(rest)
			if rest == st.MakeTarget {
				target := st.MakeTarget
				a.clearState(userID)
				a.runMake(bot, chatID, target)
				return true
			}
		}
		a.replyMarkdown(bot, chatID, fmt.Sprintf("Reply `CONFIRM %s` to proceed, or /cancel.", st.MakeTarget))
		return true

	case stateTorrentLink:
		link := strings.TrimSpace(text)
		isMagnet, ok := torrent.ClassifyLink(link)
		if !ok {
			a.reply(bot, chatID, "That doesn't look like a magnet link or a .torrent URL. Try again, or /cancel.")
			return true
		}
		st.TorrentLink = link
		st.TorrentIsMagnet = isMagnet
		st.Kind = stateTorrentDest
		st.ExpiresAt = time.Now().Add(3 * time.Minute)
		a.setState(userID, st)

		kb := tgbotapi.NewReplyKeyboard(
			tgbotapi.NewKeyboardButtonRow(
				tgbotapi.NewKeyboardButton("movies"),
				tgbotapi.NewKeyboardButton("series"),
			),
		)
		kb.OneTimeKeyboard = true
		m := tgbotapi.NewMessage(chatID, "Where do you want to download it? (movies/series)")
		m.ReplyMarkup = kb
		_, _ = bot.Send(m)
		return true

	case stateTorrentDest:
		choice := strings.ToLower(strings.TrimSpace(text))
		var destName, destPath string
		switch choice {
		case "movies":
			destName, destPath = "movies", a.cfg.MoviesDir
		case "series":
			destName, destPath = "series", a.cfg.SeriesDir
		default:
			a.reply(bot, chatID, "Please reply `movies` or `series` (or /cancel).")
			return true
		}

		st.TorrentDestName = destName
		st.TorrentDestPath = destPath

		a.reply(bot, chatID, "Fetching torrent info…")
		preview, err := a.buildTorrentPreview(userID, st)
		if err != nil {
			a.clearState(userID)
			a.replyWithRemoveKeyboard(bot, chatID, "Torrent preview failed: "+err.Error())
			a.sendHelpTorrentMenu(bot, chatID)
			return true
		}

		st.Kind = stateTorrentConf
		st.ExpiresAt = time.Now().Add(2 * time.Minute)
		a.setState(userID, st)

		a.sendConfirmCancel(bot, chatID, preview+"\n\n*Confirm* to start, or *cancel*.")
		return true

	case stateTorrentConf:
		switch strings.ToUpper(strings.TrimSpace(text)) {
		case "CONFIRM", "YES", "Y":
			err := a.confirmTorrent(st)
			a.clearState(userID)
			if err != nil {
				a.replyWithRemoveKeyboard(bot, chatID, "Failed to start torrent: "+err.Error())
			} else {
				a.replyWithRemoveKeyboard(bot, chatID, "✅ Torrent started.")
			}
			a.sendHelpTorrentMenu(bot, chatID)
			return true
		case "CANCEL", "NO", "N":
			_ = a.cancelTorrent(st)
			a.clearState(userID)
			a.replyWithRemoveKeyboard(bot, chatID, "Cancelled.")
			a.sendHelpTorrentMenu(bot, chatID)
			return true
		default:
			a.sendConfirmCancel(bot, chatID, "Reply CONFIRM to start, or CANCEL.")
			return true
		}
	}

	return false
}

func (a *App) runMake(bot *tgbotapi.BotAPI, chatID int64, target string) {
	a.logf("make: run target=%q", target)
	a.replyMarkdown(bot, chatID, fmt.Sprintf("Running `%s`…", target))

	a.globalExec.Lock()
	defer a.globalExec.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), a.cfg.MakeTimeout)
	defer cancel()

	out, err := makefile.RunTarget(ctx, makefile.RunConfig{
		Backend:      a.cfg.ActionBackend,
		MakefilePath: a.cfg.MakefilePath,
		PiActionsCmd: a.cfg.PiActionsCmd,
		Target:       target,
	})

	ok := err == nil
	if err != nil {
		a.logf("make: error target=%q err=%v", target, err)
	} else {
		a.logf("make: done target=%q", target)
	}

	for _, chunk := range telegramfmt.SplitMessage(telegramfmt.MakeResult(target, ok, out)) {
		a.replyMarkdown(bot, chatID, chunk)
	}
}

func (a *App) buildTorrentPreview(userID int64, st *state) (string, error) {
	// global exec lock: avoid mixing heavy operations
	a.globalExec.Lock()
	defer a.globalExec.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), a.cfg.MetadataTimeout+30*time.Second)
	defer cancel()

	prev, err := torrent.Preview(ctx, torrent.PreviewConfig{
		Transmission:   a.tx,
		MetadataWait:   a.cfg.MetadataTimeout,
		Link:           st.TorrentLink,
		IsMagnet:       st.TorrentIsMagnet,
		DestinationDir: st.TorrentDestPath,
	})
	if err != nil {
		return "", err
	}

	st.TorrentName = prev.Name
	st.TorrentTotalSize = prev.TotalSize
	if prev.AddedID != nil {
		st.TorrentAddedID = prev.AddedID
	}
	a.setState(userID, st)

	return fmt.Sprintf(
		"*Torrent*\n"+
			"• name: `%s`\n"+
			"• total size: `%s`\n"+
			"• free space in %s: `%s`\n"+
			"• destination: `%s` (%s)",
		emptyIf(prev.Name, "(unknown yet)"),
		torrent.FormatBytes(prev.TotalSize),
		st.TorrentDestName,
		torrent.FormatBytes(prev.FreeBytes),
		st.TorrentDestPath,
		st.TorrentDestName,
	), nil
}

func (a *App) confirmTorrent(st *state) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	return torrent.Confirm(ctx, torrent.ConfirmConfig{
		Transmission:   a.tx,
		Link:           st.TorrentLink,
		IsMagnet:       st.TorrentIsMagnet,
		DestinationDir: st.TorrentDestPath,
		ExistingID:     st.TorrentAddedID,
	})
}

func (a *App) cancelTorrent(st *state) error {
	if st.TorrentAddedID == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return a.tx.Remove(ctx, []int64{*st.TorrentAddedID}, false)
}

func (a *App) reply(bot *tgbotapi.BotAPI, chatID int64, text string) {
	a.logf("send: chat_id=%d text=%q", chatID, sanitizeForLog(text, a.cfg.LogUpdatesFull))
	m := tgbotapi.NewMessage(chatID, text)
	_, err := bot.Send(m)
	if err != nil {
		log.Printf("send: %v", err)
	}
}

func (a *App) replyMarkdown(bot *tgbotapi.BotAPI, chatID int64, text string) {
	a.logf("send: chat_id=%d text=%q (markdown)", chatID, sanitizeForLog(text, a.cfg.LogUpdatesFull))
	m := tgbotapi.NewMessage(chatID, text)
	m.ParseMode = tgbotapi.ModeMarkdown
	_, err := bot.Send(m)
	if err != nil {
		// Fall back to plain text if Telegram rejects the formatting.
		log.Printf("send markdown: %v", err)
		m.ParseMode = ""
		_, _ = bot.Send(m)
	}
}

func helpTorrentReplyKeyboard() tgbotapi.ReplyKeyboardMarkup {
	kb := tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton("/help"),
			tgbotapi.NewKeyboardButton("/torrent"),
		),
	)
	kb.ResizeKeyboard = true
	return kb
}

func (a *App) replyWithHelpTorrentMenu(bot *tgbotapi.BotAPI, chatID int64, text string) {
	a.logf("send: chat_id=%d text=%q (with help menu)", chatID, sanitizeForLog(text, a.cfg.LogUpdatesFull))
	m := tgbotapi.NewMessage(chatID, text)
	m.ReplyMarkup = helpTorrentReplyKeyboard()
	_, err := bot.Send(m)
	if err != nil {
		log.Printf("send: %v", err)
	}
}

func (a *App) sendHelpTorrentMenu(bot *tgbotapi.BotAPI, chatID int64) {
	a.logf("send: chat_id=%d help_torrent_menu", chatID)
	m := tgbotapi.NewMessage(chatID, "Shortcuts:")
	m.ReplyMarkup = helpTorrentReplyKeyboard()
	_, err := bot.Send(m)
	if err != nil {
		log.Printf("send: %v", err)
	}
}

func (a *App) replyWithRemoveKeyboard(bot *tgbotapi.BotAPI, chatID int64, text string) {
	a.logf("send: chat_id=%d text=%q (remove keyboard)", chatID, sanitizeForLog(text, a.cfg.LogUpdatesFull))
	m := tgbotapi.NewMessage(chatID, text)
	m.ReplyMarkup = tgbotapi.NewRemoveKeyboard(true)
	_, err := bot.Send(m)
	if err != nil {
		log.Printf("send: %v", err)
	}
}

func (a *App) sendConfirmCancel(bot *tgbotapi.BotAPI, chatID int64, prompt string) {
	a.logf("send: chat_id=%d confirm_cancel", chatID)
	kb := tgbotapi.NewReplyKeyboard(
		tgbotapi.NewKeyboardButtonRow(
			tgbotapi.NewKeyboardButton("CONFIRM"),
			tgbotapi.NewKeyboardButton("CANCEL"),
		),
	)
	kb.OneTimeKeyboard = true
	m := tgbotapi.NewMessage(chatID, prompt)
	m.ParseMode = tgbotapi.ModeMarkdown
	m.ReplyMarkup = kb
	_, err := bot.Send(m)
	if err != nil {
		log.Printf("send: %v", err)
	}
}

func (a *App) getState(userID int64) *state {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.userState[userID]
}

func (a *App) setState(userID int64, st *state) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.userState[userID] = st
}

func (a *App) clearState(userID int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.userState, userID)
}

func helpText() string {
	return strings.TrimSpace(`
Commands:
- /make <target>  Run a Makefile target (allowlisted via .PHONY)
- /torrent        Add a torrent (magnet or .torrent URL) via Transmission RPC
- /cancel         Cancel current flow
`)
}

func needsConfirm(target string) bool {
	switch target {
	case "reboot", "shutdown", "ha-clean", "restore", "upgrade", "backup-push":
		return true
	default:
		return false
	}
}

func emptyIf(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func (a *App) logf(format string, args ...any) {
	if !a.cfg.LogUpdates {
		return
	}
	log.Printf(format, args...)
}

func sanitizeForLog(text string, full bool) string {
	s := strings.TrimSpace(text)
	if s == "" {
		return ""
	}
	if len(s) > 500 {
		s = s[:500] + "...(truncated)"
	}
	if full {
		return s
	}
	// Redact torrent/magnet links and any raw URLs by default (still shows that something was sent).
	if strings.Contains(s, "magnet:?") {
		return "[redacted-magnet]"
	}
	if u, err := url.Parse(s); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		return "[redacted-url]"
	}
	return s
}


