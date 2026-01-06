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

type TorrentGetResponse struct {
	Result    string `json:"result"`
	Arguments struct {
		Torrents []struct {
			ID        int64  `json:"id"`
			Name      string `json:"name"`
			TotalSize int64  `json:"totalSize"`
			SizeWhenDone int64 `json:"sizeWhenDone"`
			PercentDone float64 `json:"percentDone"`
			MetadataPercentComplete float64 `json:"metadataPercentComplete"`
		} `json:"torrents"`
	} `json:"arguments"`
}

func (c *Client) Get(ctx context.Context, ids []int64) (*TorrentGetResponse, error) {
	args := map[string]any{
		"fields": []string{"id", "name", "totalSize", "sizeWhenDone", "percentDone", "metadataPercentComplete"},
		"ids":    ids,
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

func (c *Client) Remove(ctx context.Context, ids []int64, deleteLocalData bool) error {
	return c.Call(ctx, "torrent-remove", map[string]any{"ids": ids, "delete-local-data": deleteLocalData}, nil)
}


