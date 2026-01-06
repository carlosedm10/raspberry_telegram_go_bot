package main

import (
	"log"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"github.com/carlosedm10/raspberry_telegram_go_bot/internal/app"
	"github.com/carlosedm10/raspberry_telegram_go_bot/internal/config"
)

func main() {
	cfg, err := config.FromEnv()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	bot, err := tgbotapi.NewBotAPI(cfg.BotToken)
	if err != nil {
		log.Fatalf("telegram: %v", err)
	}

	if cfg.Debug {
		bot.Debug = true
	}

	// Log effective config (no secrets)
	var ids []int64
	for id := range cfg.AllowedUserIDs {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	var idStrs []string
	for _, id := range ids {
		idStrs = append(idStrs, strconv.FormatInt(id, 10))
	}
	log.Printf("config: privateOnly=%v allowlist=%s logUpdates=%v logUpdatesFull=%v makefile=%s backend=%s txURL=%s",
		cfg.PrivateChatOnly,
		strings.Join(idStrs, ","),
		cfg.LogUpdates,
		cfg.LogUpdatesFull,
		cfg.MakefilePath,
		cfg.ActionBackend,
		cfg.TransmissionURL,
	)

	log.Printf("bot started as @%s", bot.Self.UserName)

	a, err := app.New(cfg)
	if err != nil {
		log.Fatalf("app: %v", err)
	}

	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60
	updates := bot.GetUpdatesChan(u)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	for {
		select {
		case <-stop:
			log.Printf("stopping...")
			bot.StopReceivingUpdates()
			return
		case upd, ok := <-updates:
			if !ok {
				return
			}
			a.HandleUpdate(bot, upd)
		}
	}
}


