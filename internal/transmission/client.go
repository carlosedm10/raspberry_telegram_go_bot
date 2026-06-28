package transmission

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

type Config struct {
	URL      string
	Username string
	Password string
}

type Client struct {
	cfg Config
	hc  *http.Client

	mu        sync.Mutex
	sessionID string
}

func New(cfg Config) *Client {
	return &Client{
		cfg: cfg,
		hc: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

type rpcReq struct {
	Method    string         `json:"method"`
	Arguments map[string]any `json:"arguments,omitempty"`
	Tag       int            `json:"tag,omitempty"`
}

type rpcResp struct {
	Result    string                 `json:"result"`
	Arguments map[string]json.RawMessage `json:"arguments,omitempty"`
}

func (c *Client) Call(ctx context.Context, method string, args map[string]any, out any) error {
	body, _ := json.Marshal(rpcReq{Method: method, Arguments: args})

	// Retry once on 409 to get session id
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, "POST", c.cfg.URL, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")

		if c.cfg.Username != "" || c.cfg.Password != "" {
			auth := base64.StdEncoding.EncodeToString([]byte(c.cfg.Username + ":" + c.cfg.Password))
			req.Header.Set("Authorization", "Basic "+auth)
		}

		if sid := c.getSessionID(); sid != "" {
			req.Header.Set("X-Transmission-Session-Id", sid)
		}

		resp, err := c.hc.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()

		if resp.StatusCode == 409 {
			// session id required
			sid := resp.Header.Get("X-Transmission-Session-Id")
			if sid != "" {
				c.setSessionID(sid)
			}
			continue
		}

		b, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("rpc http %d: %s", resp.StatusCode, string(b))
		}

		var r rpcResp
		if err := json.Unmarshal(b, &r); err != nil {
			return err
		}
		if r.Result != "success" {
			return fmt.Errorf("rpc result: %s", r.Result)
		}

		if out != nil {
			if err := json.Unmarshal(b, out); err != nil {
				return err
			}
		}
		return nil
	}

	return fmt.Errorf("rpc session id negotiation failed")
}

func (c *Client) getSessionID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sessionID
}

func (c *Client) setSessionID(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sessionID = s
}

// --- Helpers for common methods ---

type TorrentAddResponse struct {
	Result    string `json:"result"`
	Arguments struct {
		TorrentAdded struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"torrent-added"`
		TorrentDuplicate struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"torrent-duplicate"`
	} `json:"arguments"`
}

func (c *Client) Add(ctx context.Context, linkOrURL string, downloadDir string, paused bool) (*TorrentAddResponse, error) {
	args := map[string]any{
		"filename":     linkOrURL,
		"paused":       paused,
		"download-dir": downloadDir,
	}
	var resp TorrentAddResponse
	if err := c.Call(ctx, "torrent-add", args, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// TorrentRow matches Transmission torrent-get fields (snake_case in spec; some builds use camelCase).
type TorrentRow struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	TotalSz  int64  `json:"total_size"`
	TotalSzC int64  `json:"totalSize"`
	SizeDone int64  `json:"size_when_done"`
	SizeDoneC int64 `json:"sizeWhenDone"`
	PctDone  float64 `json:"percent_done"`
	PctDoneC float64 `json:"percentDone"`
	MetaPct  float64 `json:"metadata_percent_complete"`
	MetaPctC float64 `json:"metadataPercentComplete"`
}

func (t TorrentRow) TotalSize() int64 {
	if t.TotalSz != 0 {
		return t.TotalSz
	}
	return t.TotalSzC
}

func (t TorrentRow) SizeWhenDone() int64 {
	if t.SizeDone != 0 {
		return t.SizeDone
	}
	return t.SizeDoneC
}

func (t TorrentRow) MetadataPct() float64 {
	if t.MetaPct > t.MetaPctC {
		return t.MetaPct
	}
	return t.MetaPctC
}

type TorrentGetResponse struct {
	Result    string `json:"result"`
	Arguments struct {
		Torrents []TorrentRow `json:"torrents"`
	} `json:"arguments"`
}

func (c *Client) Get(ctx context.Context, ids []int64) (*TorrentGetResponse, error) {
	args := map[string]any{
		"fields": []string{
			"id", "name", "total_size", "size_when_done", "percent_done", "metadata_percent_complete",
		},
		"ids": ids,
	}
	var resp TorrentGetResponse
	if err := c.Call(ctx, "torrent-get", args, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) Start(ctx context.Context, ids []int64) error {
	return c.Call(ctx, "torrent-start", map[string]any{"ids": ids}, nil)
}

func (c *Client) Stop(ctx context.Context, ids []int64) error {
	return c.Call(ctx, "torrent-stop", map[string]any{"ids": ids}, nil)
}

// Set calls torrent-set (per-torrent limits, etc.). Keys must match RPC spec (e.g. downloadLimited, downloadLimit).
func (c *Client) Set(ctx context.Context, ids []int64, kv map[string]any) error {
	args := map[string]any{"ids": ids}
	for k, v := range kv {
		args[k] = v
	}
	return c.Call(ctx, "torrent-set", args, nil)
}

func (c *Client) Remove(ctx context.Context, ids []int64, deleteLocalData bool) error {
	return c.Call(ctx, "torrent-remove", map[string]any{"ids": ids, "delete-local-data": deleteLocalData}, nil)
}


