package telegramfmt

import (
	"fmt"
	"strings"
)

const maxTelegramMessage = 4096

// MakeResult formats make stdout for Telegram Markdown (legacy).
func MakeResult(target string, ok bool, output string) string {
	status := "✅ Done"
	if !ok {
		status = "❌ Error"
	}

	body := strings.TrimSpace(sanitizeCodeFence(output))
	body = truncate(body, 3400)

	return fmt.Sprintf("%s (`%s`):\n```\n%s\n```", status, escapeInline(target), body)
}

func sanitizeCodeFence(s string) string {
	return strings.ReplaceAll(s, "```", "'''")
}

func escapeInline(s string) string {
	replacer := strings.NewReplacer(
		"_", "\\_",
		"*", "\\*",
		"`", "\\`",
		"[", "\\[",
	)
	return replacer.Replace(s)
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "\n...(truncated)"
}

// SplitMessage splits text into chunks that fit Telegram's message limit.
func SplitMessage(text string) []string {
	if len(text) <= maxTelegramMessage {
		return []string{text}
	}

	var chunks []string
	for len(text) > 0 {
		n := maxTelegramMessage
		if n > len(text) {
			n = len(text)
		}
		// Prefer breaking on newlines.
		if n == maxTelegramMessage && len(text) > n {
			if i := strings.LastIndex(text[:n], "\n"); i > maxTelegramMessage/2 {
				n = i + 1
			}
		}
		chunks = append(chunks, text[:n])
		text = text[n:]
	}
	return chunks
}
