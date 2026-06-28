package torrent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"

	bencode "github.com/jackpal/bencode-go"

	"github.com/carlosedm10/raspberry_telegram_go_bot/internal/transmission"
)

func ClassifyLink(link string) (isMagnet bool, ok bool) {
	link = strings.TrimSpace(link)
	if strings.HasPrefix(link, "magnet:?") {
		return true, true
	}
	u, err := url.Parse(link)
	if err != nil {
		return false, false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false, false
	}
	// Heuristic: allow URLs containing ".torrent"
	if strings.Contains(strings.ToLower(u.Path), ".torrent") {
		return false, true
	}
	return false, false
}

type PreviewConfig struct {
	Transmission   *transmission.Client
	MetadataWait   time.Duration
	Link           string
	IsMagnet       bool
	DestinationDir string
}

type PreviewResult struct {
	Name      string
	TotalSize int64
	FreeBytes int64
	AddedID   *int64
}

func Preview(ctx context.Context, cfg PreviewConfig) (PreviewResult, error) {
	free, err := freeBytes(cfg.DestinationDir)
	if err != nil {
		return PreviewResult{}, err
	}

	if cfg.IsMagnet {
		return previewMagnet(ctx, cfg, free)
	}

	// .torrent URL: download and parse for accurate size.
	meta, err := fetchTorrentMeta(cfg.Link)
	if err != nil {
		return PreviewResult{}, err
	}

	return PreviewResult{
		Name:      meta.Name,
		TotalSize: meta.TotalSize,
		FreeBytes: free,
		AddedID:   nil,
	}, nil
}

// previewMagnet adds the magnet paused, briefly starts with a low download limit to fetch
// metadata, polls metadata_percent_complete / total_size, then stops so nothing runs until confirm.
func previewMagnet(ctx context.Context, cfg PreviewConfig, free int64) (PreviewResult, error) {
	if cfg.MetadataWait <= 0 {
		cfg.MetadataWait = 45 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.MetadataWait)
	defer cancel()

	resp, err := cfg.Transmission.Add(ctx, cfg.Link, cfg.DestinationDir, true)
	if err != nil {
		return PreviewResult{}, err
	}

	var id int64
	name := ""
	if resp.Arguments.TorrentAdded.ID != 0 {
		id = resp.Arguments.TorrentAdded.ID
		name = resp.Arguments.TorrentAdded.Name
	} else if resp.Arguments.TorrentDuplicate.ID != 0 {
		id = resp.Arguments.TorrentDuplicate.ID
		name = resp.Arguments.TorrentDuplicate.Name
	} else {
		return PreviewResult{}, errors.New("transmission: add returned no id")
	}

	ids := []int64{id}
	stop := func() {
		_ = cfg.Transmission.Stop(context.Background(), ids)
	}
	defer stop()

	// Throttle per-torrent download (kB/s) while we fetch metadata (best-effort).
	_ = cfg.Transmission.Set(ctx, ids, map[string]any{
		"downloadLimited": true,
		"downloadLimit":   1,
	})

	if err := cfg.Transmission.Start(ctx, ids); err != nil {
		return PreviewResult{}, err
	}

	total := int64(0)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return PreviewResult{
				Name:      name,
				TotalSize: total,
				FreeBytes: free,
				AddedID:   &id,
			}, nil
		case <-ticker.C:
			r, err := cfg.Transmission.Get(ctx, ids)
			if err != nil || len(r.Arguments.Torrents) != 1 {
				continue
			}
			t := r.Arguments.Torrents[0]
			if t.Name != "" {
				name = t.Name
			}
			if t.TotalSize() > 0 {
				total = t.TotalSize()
			} else if t.SizeWhenDone() > 0 {
				total = t.SizeWhenDone()
			}
			metaDone := t.MetadataPct() >= 1.0
			if metaDone || total > 0 {
				return PreviewResult{
					Name:      name,
					TotalSize: total,
					FreeBytes: free,
					AddedID:   &id,
				}, nil
			}
		}
	}
}

type ConfirmConfig struct {
	Transmission   *transmission.Client
	Link           string
	IsMagnet       bool
	DestinationDir string
	ExistingID     *int64
}

func Confirm(ctx context.Context, cfg ConfirmConfig) error {
	if cfg.IsMagnet {
		if cfg.ExistingID == nil {
			return errors.New("missing existing torrent id")
		}
		return cfg.Transmission.Start(ctx, []int64{*cfg.ExistingID})
	}

	// .torrent URL: add it now (not paused)
	_, err := cfg.Transmission.Add(ctx, cfg.Link, cfg.DestinationDir, false)
	return err
}

type torrentMeta struct {
	Name      string
	TotalSize int64
}

type bTorrent struct {
	Info bInfo `bencode:"info"`
}

type bInfo struct {
	Name   string  `bencode:"name"`
	Length int64   `bencode:"length"`
	Files  []bFile `bencode:"files"`
}

type bFile struct {
	Length int64    `bencode:"length"`
	Path   []string `bencode:"path"`
}

func fetchTorrentMeta(torrentURL string) (torrentMeta, error) {
	req, err := http.NewRequest("GET", torrentURL, nil)
	if err != nil {
		return torrentMeta{}, err
	}
	hc := &http.Client{Timeout: 30 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return torrentMeta{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return torrentMeta{}, fmt.Errorf("torrent url http %d: %s", resp.StatusCode, string(b))
	}

	// limit to 10MB
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return torrentMeta{}, err
	}

	var t bTorrent
	if err := bencode.Unmarshal(bytes.NewReader(raw), &t); err != nil {
		return torrentMeta{}, err
	}

	total := int64(0)
	if len(t.Info.Files) > 0 {
		for _, f := range t.Info.Files {
			total += f.Length
		}
	} else {
		total = t.Info.Length
	}

	return torrentMeta{Name: t.Info.Name, TotalSize: total}, nil
}

func freeBytes(path string) (int64, error) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	if !st.IsDir() {
		return 0, fmt.Errorf("not a directory: %s", path)
	}

	var fs syscall.Statfs_t
	if err := syscall.Statfs(path, &fs); err != nil {
		return 0, err
	}
	return int64(fs.Bavail) * int64(fs.Bsize), nil
}

func FormatBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for n >= div*unit && exp < 6 {
		div *= unit
		exp++
	}
	value := float64(n) / float64(div)
	suffix := []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}[exp]
	return fmt.Sprintf("%.2f %s", value, suffix)
}


