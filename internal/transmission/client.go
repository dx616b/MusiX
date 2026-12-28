package transmission

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

type Client struct {
	url        string
	username   string
	password   string
	httpClient *http.Client
}

type Torrent struct {
	ID          int     `json:"id"`
	Name        string  `json:"name"`
	Status      int     `json:"status"`
	PercentDone float64 `json:"percentDone"`
	DownloadDir string  `json:"downloadDir"`
	HashString  string  `json:"hashString"`

	SizeWhenDone   int64  `json:"sizeWhenDone"`
	RateDownload   int64  `json:"rateDownload"`
	RateUpload     int64  `json:"rateUpload"`
	ETA            int    `json:"eta"`
	Error          int    `json:"error"`
	ErrorString    string `json:"errorString"`
	PeersConnected int    `json:"peersConnected"`
}

// Ref identifies a torrent: an int session id, or an info-hash string. Prefer the hash, because
// Transmission ids are only valid for one daemon run and can point at a different torrent after a restart.
type Ref = interface{}

type rpcResponse struct {
	Arguments map[string]interface{} `json:"arguments"`
	Result    string                 `json:"result"`
}

func New(url, username, password string) *Client {
	if strings.TrimSpace(url) == "" {
		url = envOr("TRANSMISSION_URL", "http://127.0.0.1:9091/transmission/rpc")
	}
	if username == "" {
		username = os.Getenv("TRANSMISSION_USER")
	}
	if password == "" {
		password = os.Getenv("TRANSMISSION_PASS")
	}
	return &Client{
		url:      url,
		username: username,
		password: password,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

func NewFromEnv() *Client {
	return New("", "", "")
}

func (c *Client) Configure(url, username, password string) {
	c.url = strings.TrimSpace(url)
	c.username = strings.TrimSpace(username)
	c.password = password
}

func (c *Client) Configured() bool {
	return strings.TrimSpace(c.url) != ""
}

func (c *Client) AddMagnet(ctx context.Context, magnet string) (id int, err error) {
	id, _, err = c.AddMagnetPaused(ctx, magnet, false)
	return id, err
}

// AddMagnetPaused adds a magnet, optionally paused (used to pick files before the download starts).
// It returns Transmission's session id and the torrent's info hash.
func (c *Client) AddMagnetPaused(ctx context.Context, magnet string, paused bool) (id int, hash string, err error) {
	resp, err := c.rpc(ctx, map[string]interface{}{
		"method": "torrent-add",
		"arguments": map[string]interface{}{
			"filename": strings.TrimSpace(magnet),
			"paused":   paused,
		},
	})
	if err != nil {
		return 0, "", err
	}
	args := resp.Arguments
	for _, key := range []string{"torrent-added", "torrent-duplicate"} {
		if v, ok := args[key].(map[string]interface{}); ok {
			idf, _ := v["id"].(float64)
			h, _ := v["hashString"].(string)
			return int(idf), strings.ToLower(h), nil
		}
	}
	return 0, "", fmt.Errorf("transmission torrent-add: no torrent id in response")
}

// ListTorrents returns all torrents.
func (c *Client) ListTorrents(ctx context.Context) ([]Torrent, error) {
	return c.ListTorrentsByRef(ctx, nil)
}

// ListTorrentsByRef returns only the given torrents; nil refs means all torrents.
func (c *Client) ListTorrentsByRef(ctx context.Context, ids []Ref) ([]Torrent, error) {
	args := map[string]interface{}{
		"fields": []string{"id", "name", "status", "percentDone", "downloadDir", "hashString", "sizeWhenDone", "rateDownload", "rateUpload", "eta", "error", "errorString", "peersConnected"},
	}
	if ids != nil {
		args["ids"] = ids
	}
	resp, err := c.rpc(ctx, map[string]interface{}{"method": "torrent-get", "arguments": args})
	if err != nil {
		return nil, err
	}
	raw, ok := resp.Arguments["torrents"].([]interface{})
	if !ok {
		return nil, nil
	}
	out := make([]Torrent, 0, len(raw))
	for _, item := range raw {
		b, _ := json.Marshal(item)
		var t Torrent
		if json.Unmarshal(b, &t) == nil {
			out = append(out, t)
		}
	}
	return out, nil
}

// Ping verifies connectivity and credentials via session-get and returns the Transmission version.
func (c *Client) Ping(ctx context.Context) (string, error) {
	resp, err := c.rpc(ctx, map[string]interface{}{"method": "session-get"})
	if err != nil {
		return "", err
	}
	v, _ := resp.Arguments["version"].(string)
	return v, nil
}

func (c *Client) torrentAction(ctx context.Context, method string, id Ref, extra map[string]interface{}) error {
	args := map[string]interface{}{"ids": []Ref{id}}
	for k, v := range extra {
		args[k] = v
	}
	_, err := c.rpc(ctx, map[string]interface{}{"method": method, "arguments": args})
	return err
}

// TorrentFile is one file in a torrent with its download progress.
type TorrentFile struct {
	Name           string `json:"name"`
	Length         int64  `json:"length"`
	BytesCompleted int64  `json:"bytesCompleted"`
	Wanted         bool   `json:"wanted"`
}

// Files lists a torrent's files with per-file progress.
func (c *Client) Files(ctx context.Context, id Ref) ([]TorrentFile, error) {
	resp, err := c.rpc(ctx, map[string]interface{}{
		"method": "torrent-get",
		"arguments": map[string]interface{}{
			"ids":    []Ref{id},
			"fields": []string{"id", "files", "fileStats"},
		},
	})
	if err != nil {
		return nil, err
	}
	torrents, _ := resp.Arguments["torrents"].([]interface{})
	if len(torrents) == 0 {
		return nil, fmt.Errorf("torrent %d not found", id)
	}
	t, _ := torrents[0].(map[string]interface{})
	files, _ := t["files"].([]interface{})
	stats, _ := t["fileStats"].([]interface{})
	out := make([]TorrentFile, 0, len(files))
	for i, raw := range files {
		f, _ := raw.(map[string]interface{})
		tf := TorrentFile{Wanted: true}
		tf.Name, _ = f["name"].(string)
		if v, ok := f["length"].(float64); ok {
			tf.Length = int64(v)
		}
		if v, ok := f["bytesCompleted"].(float64); ok {
			tf.BytesCompleted = int64(v)
		}
		if i < len(stats) {
			if st, ok := stats[i].(map[string]interface{}); ok {
				if w, ok := st["wanted"].(bool); ok {
					tf.Wanted = w
				}
			}
		}
		out = append(out, tf)
	}
	return out, nil
}

// FileCount returns how many files the torrent has; 0 while metadata is still being fetched.
func (c *Client) FileCount(ctx context.Context, id Ref) (int, error) {
	resp, err := c.rpc(ctx, map[string]interface{}{
		"method": "torrent-get",
		"arguments": map[string]interface{}{
			"ids":    []Ref{id},
			"fields": []string{"id", "files"},
		},
	})
	if err != nil {
		return 0, err
	}
	torrents, _ := resp.Arguments["torrents"].([]interface{})
	if len(torrents) == 0 {
		return 0, fmt.Errorf("torrent %d not found", id)
	}
	t, _ := torrents[0].(map[string]interface{})
	files, _ := t["files"].([]interface{})
	return len(files), nil
}

// SetWantedFiles marks only the given file indexes as wanted; every other file is skipped.
func (c *Client) SetWantedFiles(ctx context.Context, id Ref, wanted, unwanted []int) error {
	extra := map[string]interface{}{"files-wanted": wanted}
	if len(unwanted) > 0 {
		extra["files-unwanted"] = unwanted
	}
	return c.torrentAction(ctx, "torrent-set", id, extra)
}

func (c *Client) Pause(ctx context.Context, id Ref) error {
	return c.torrentAction(ctx, "torrent-stop", id, nil)
}

func (c *Client) Resume(ctx context.Context, id Ref) error {
	return c.torrentAction(ctx, "torrent-start", id, nil)
}

func (c *Client) Remove(ctx context.Context, id Ref, deleteData bool) error {
	return c.torrentAction(ctx, "torrent-remove", id, map[string]interface{}{"delete-local-data": deleteData})
}

func (c *Client) rpc(ctx context.Context, body map[string]interface{}) (*rpcResponse, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	do := func(session string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, strings.NewReader(string(payload)))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if session != "" {
			req.Header.Set("X-Transmission-Session-Id", session)
		}
		if c.username != "" {
			req.SetBasicAuth(c.username, c.password)
		}
		return c.httpClient.Do(req)
	}
	res, err := do("")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusConflict {
		sid := res.Header.Get("X-Transmission-Session-Id")
		_ = res.Body.Close()
		res, err = do(sid)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("transmission http %d", res.StatusCode)
	}
	var out rpcResponse
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, err
	}
	if out.Result != "success" {
		return nil, fmt.Errorf("transmission: %s", out.Result)
	}
	return &out, nil
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}
