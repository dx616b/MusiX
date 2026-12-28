package handlers

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	log "github.com/dx616b/musicx/internal/log"
	"github.com/dx616b/musicx/internal/magnetmetadata"
	"github.com/dx616b/musicx/internal/prowlarr"
	"github.com/dx616b/musicx/internal/search"
	"github.com/dx616b/musicx/internal/settings"
	"github.com/dx616b/musicx/internal/store"
	"github.com/dx616b/musicx/internal/transmission"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/adaptor"
)

type API struct {
	Search       *search.Service
	Store        *store.Store
	Transmission *transmission.Client
	prowlarrRef  **prowlarr.Prowlarr
	Settings     *settings.Manager

	preparing sync.Map // info hash -> struct{}: paused while files are being selected

	liveMu      sync.Mutex
	liveCache   map[string]transmission.Torrent
	liveOK      bool
	liveFetched time.Time
}

const liveCacheTTL = 1500 * time.Millisecond

var btihRe = regexp.MustCompile(`(?i)btih:([a-f0-9]{40}|[a-z2-7]{32})`)

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// rowHash returns the row's validated lowercase info hash, or "" when it cannot be used to address Transmission.
func rowHash(row store.Download) string {
	h := strings.ToLower(strings.TrimSpace(row.InfoHash))
	if len(h) == 40 && btihHex.MatchString(h) {
		return h
	}
	return ""
}

var btihHex = regexp.MustCompile(`^[a-f0-9]{40}$`)

func infoHashOf(infoHash, magnet string) string {
	if h := strings.ToLower(strings.TrimSpace(infoHash)); h != "" {
		return h
	}
	if m := btihRe.FindStringSubmatch(magnet); len(m) == 2 && len(m[1]) == 40 {
		return strings.ToLower(m[1])
	}
	return ""
}

func NewAPI(s *search.Service, st *store.Store, tx *transmission.Client, pr **prowlarr.Prowlarr, sm *settings.Manager) *API {
	return &API{Search: s, Store: st, Transmission: tx, prowlarrRef: pr, Settings: sm}
}

func (a *API) prowlarrClient() *prowlarr.Prowlarr {
	if a.prowlarrRef == nil || *a.prowlarrRef == nil {
		return nil
	}
	return *a.prowlarrRef
}

func (a *API) Register(app fiber.Router) {
	api := app.Group("/api")
	api.Get("/health", a.Health)
	api.Get("/settings", a.GetSettings)
	api.Put("/settings", a.PutSettings)
	api.Post("/settings/test", a.TestSettings)
	api.Get("/search", a.SearchTorrents)
	api.Get("/searches", a.ListSearches)
	api.Delete("/searches", a.DeleteSearches)
	api.Get("/torrent/preview", a.TorrentPreview)
	api.Delete("/torrent/session", a.ReleaseTorrentSession)
	api.Post("/torrent/sessions/release", a.ReleaseTorrentSessions)
	api.Get("/torrent/stream", a.TorrentStream)
	api.Get("/downloads", a.ListDownloads)
	api.Post("/downloads", a.CreateDownload)
	api.Get("/downloads/:id/files", a.DownloadFiles)
	api.Post("/downloads/:id/pause", a.PauseDownload)
	api.Post("/downloads/:id/resume", a.ResumeDownload)
	api.Delete("/downloads/:id", a.RemoveDownload)
}

func (a *API) Health(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"status":       "ok",
		"prowlarr":     a.Search.Prowlarr != nil,
		"jackett":      a.Search.Jackett != nil,
		"transmission": a.Transmission != nil && a.Transmission.Configured(),
	})
}

func (a *API) GetSettings(c *fiber.Ctx) error {
	return c.JSON(a.Settings.Get())
}

func (a *API) PutSettings(c *fiber.Ctx) error {
	var body settings.Update
	if err := c.BodyParser(&body); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid json body")
	}
	pub, err := a.Settings.Update(body)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	return c.JSON(pub)
}

func (a *API) SearchTorrents(c *fiber.Ctx) error {
	q := strings.TrimSpace(c.Query("q"))
	if q == "" {
		return fiber.NewError(fiber.StatusBadRequest, "q is required")
	}
	musicOnly := true
	if raw := strings.TrimSpace(c.Query("musicOnly")); raw != "" {
		switch strings.ToLower(raw) {
		case "0", "false", "no", "off":
			musicOnly = false
		}
	}
	relevantOnly := true
	switch strings.ToLower(strings.TrimSpace(c.Query("relevant"))) {
	case "0", "false", "no", "off":
		relevantOnly = false
	}
	outcome, err := a.Search.SearchDetailed(c.Context(), q, musicOnly, relevantOnly)
	if err != nil {
		return fiber.NewError(fiber.StatusBadGateway, err.Error())
	}
	results := outcome.Results
	if results == nil {
		results = []search.Result{}
	}
	_ = a.Store.RecordSearch(q, toStoredResults(results))
	return c.JSON(fiber.Map{
		"query":           q,
		"musicOnly":       musicOnly,
		"results":         results,
		"partial":         outcome.Partial(),
		"pendingIndexers": nonNil(outcome.Pending),
		"failedIndexers":  nonNil(outcome.Failed),
	})
}

func (a *API) TorrentStream(c *fiber.Ctx) error {
	magnet := strings.TrimSpace(c.Query("magnet"))
	infoHash := strings.TrimSpace(c.Query("infoHash"))
	title := strings.TrimSpace(c.Query("title"))
	filePath := strings.TrimSpace(c.Query("path"))
	if filePath == "" {
		return fiber.NewError(fiber.StatusBadRequest, "path is required")
	}
	if magnet == "" && infoHash == "" {
		return fiber.NewError(fiber.StatusBadRequest, "magnet or infoHash is required")
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := magnetmetadata.ServeFile(w, r, a.prowlarrClient(), magnet, infoHash, title, filePath); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
		}
	})
	return adaptor.HTTPHandler(handler)(c)
}

func (a *API) ReleaseTorrentSession(c *fiber.Ctx) error {
	infoHash := strings.TrimSpace(c.Query("infoHash"))
	if infoHash == "" {
		return fiber.NewError(fiber.StatusBadRequest, "infoHash is required")
	}
	magnetmetadata.ReleaseSession(infoHash)
	return c.JSON(fiber.Map{"released": true, "infoHash": infoHash})
}

func (a *API) ReleaseTorrentSessions(c *fiber.Ctx) error {
	var body struct {
		InfoHashes []string `json:"infoHashes"`
	}
	if err := c.BodyParser(&body); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid JSON body")
	}
	if len(body.InfoHashes) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "infoHashes is required")
	}
	n := magnetmetadata.ReleaseSessions(body.InfoHashes)
	return c.JSON(fiber.Map{"released": n, "infoHashes": body.InfoHashes})
}

func (a *API) TorrentPreview(c *fiber.Ctx) error {
	magnet := strings.TrimSpace(c.Query("magnet"))
	infoHash := strings.TrimSpace(c.Query("infoHash"))
	title := strings.TrimSpace(c.Query("title"))
	if magnet == "" && infoHash == "" {
		return fiber.NewError(fiber.StatusBadRequest, "magnet or infoHash is required")
	}
	preview, err := magnetmetadata.PreviewRequest(c.Context(), a.prowlarrClient(), magnet, infoHash, title)
	if err != nil {
		return magnetmetadataError(c, err)
	}
	return c.JSON(preview)
}

func magnetmetadataError(c *fiber.Ctx, err error) error {
	if magnetmetadata.IsTimeout(err) {
		return c.Status(fiber.StatusGatewayTimeout).JSON(fiber.Map{
			"error":       "timeout",
			"message":     "Timed out waiting for torrent metadata from the swarm",
			"timeoutSecs": magnetmetadata.TimeoutSeconds(),
		})
	}
	return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
		"error":   "preview_failed",
		"message": err.Error(),
	})
}

func (a *API) DeleteSearches(c *fiber.Ctx) error {
	q := strings.TrimSpace(c.Query("q"))
	all := c.QueryBool("all", false)
	if all && q != "" {
		return fiber.NewError(fiber.StatusBadRequest, "use either q or all=true, not both")
	}
	if all {
		n, err := a.Store.ClearSearches()
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.JSON(fiber.Map{"cleared": n})
	}
	if q == "" {
		return fiber.NewError(fiber.StatusBadRequest, "q or all=true is required")
	}
	ok, err := a.Store.DeleteSearch(q)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	if !ok {
		return fiber.NewError(fiber.StatusNotFound, "search not found")
	}
	return c.JSON(fiber.Map{"deleted": true, "query": q})
}

func (a *API) ListSearches(c *fiber.Ctx) error {
	if q := strings.TrimSpace(c.Query("q")); q != "" {
		row, ok, err := a.Store.GetSearch(q)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		if !ok {
			return fiber.NewError(fiber.StatusNotFound, "search not found")
		}
		return c.JSON(row)
	}

	limit := c.QueryInt("limit", 50)
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	includeResults := c.QueryBool("includeResults", false)
	rows, err := a.Store.ListSearches(limit, includeResults)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	if rows == nil {
		rows = []store.Search{}
	}
	return c.JSON(fiber.Map{"searches": rows})
}

func nonNil(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func toStoredResults(in []search.Result) []store.SearchResult {
	out := make([]store.SearchResult, len(in))
	for i, r := range in {
		out[i] = store.SearchResult{
			Title:       r.Title,
			Size:        r.Size,
			Seeders:     r.Seeders,
			Peers:       r.Peers,
			Indexer:     r.Indexer,
			MagnetURI:   r.MagnetURI,
			InfoHash:    r.InfoHash,
			DownloadURL: r.DownloadURL,
		}
	}
	return out
}

// selectFilesWhenReady waits for torrent metadata, keeps only the chosen files, then starts the torrent.
// If metadata never arrives the torrent stays paused so the user can decide, instead of downloading everything.
func (a *API) selectFilesWhenReady(hash string, wanted []int) {
	defer a.preparing.Delete(hash)
	txID := hash
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		n, err := a.Transmission.FileCount(ctx, txID)
		cancel()
		if err != nil {
			log.Warnf("downloads: file selection for torrent %s: %v", txID, err)
			return
		}
		if n > 0 {
			keep := make(map[int]struct{}, len(wanted))
			var w, u []int
			for _, i := range wanted {
				if i >= 0 && i < n {
					if _, dup := keep[i]; !dup {
						keep[i] = struct{}{}
						w = append(w, i)
					}
				}
			}
			for i := 0; i < n; i++ {
				if _, ok := keep[i]; !ok {
					u = append(u, i)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if len(w) == 0 {
				log.Warnf("downloads: torrent %s: no selected file index is valid (files=%d); leaving paused", txID, n)
				return
			}
			if err := a.Transmission.SetWantedFiles(ctx, txID, w, u); err != nil {
				log.Warnf("downloads: set wanted files on torrent %s: %v", txID, err)
				return
			}
			if err := a.Transmission.Resume(ctx, txID); err != nil {
				log.Warnf("downloads: start torrent %s: %v", txID, err)
			}
			a.invalidateLive()
			return
		}
		time.Sleep(time.Second)
	}
	log.Warnf("downloads: torrent %s metadata not available after 3m; left paused", txID)
}

type createDownloadBody struct {
	Query    string `json:"query"`
	Title    string `json:"title"`
	Magnet   string `json:"magnet"`
	InfoHash string `json:"infoHash"`
	Indexer  string `json:"indexer"`
	// Files are indexes (as returned by torrent preview) of the only files to download; empty means all.
	Files     []int `json:"files"`
	FileCount int   `json:"fileCount"`
}

func (a *API) CreateDownload(c *fiber.Ctx) error {
	var body createDownloadBody
	if err := c.BodyParser(&body); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid json body")
	}
	raw := strings.TrimSpace(body.Magnet)
	if raw == "" {
		return fiber.NewError(fiber.StatusBadRequest, "magnet is required")
	}
	if a.Transmission == nil || !a.Transmission.Configured() {
		return fiber.NewError(fiber.StatusServiceUnavailable, "transmission is not configured")
	}
	if hash := infoHashOf(body.InfoHash, raw); hash != "" {
		if existing, found, err := a.Store.FindDownloadByInfoHash(hash); err == nil && found {
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{
				"error":    "already_queued",
				"message":  "Already in downloads",
				"download": existing,
			})
		}
	}
	magnet, err := prowlarr.ResolveMagnetURI(c.Context(), a.prowlarrClient(), raw, body.InfoHash, body.Title)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	selective := len(body.Files) > 0 && (body.FileCount == 0 || len(body.Files) < body.FileCount)
	txID, txHash, err := a.Transmission.AddMagnetPaused(c.Context(), magnet, selective)
	if err != nil {
		return fiber.NewError(fiber.StatusBadGateway, err.Error())
	}
	if selective {
		body.Title = fmt.Sprintf("%s [%d of %d files]", body.Title, len(body.Files), body.FileCount)
		a.preparing.Store(txHash, struct{}{})
		go a.selectFilesWhenReady(txHash, body.Files)
	}
	row, err := a.Store.CreateDownload(body.Query, body.Title, magnet, firstNonEmpty(txHash, infoHashOf(body.InfoHash, magnet)), body.Indexer, txID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	a.invalidateLive()
	return c.Status(fiber.StatusCreated).JSON(row)
}

// downloadView is a stored download plus live Transmission stats (not persisted).
type downloadView struct {
	store.Download
	SizeWhenDone   int64  `json:"sizeWhenDone,omitempty"`
	RateDownload   int64  `json:"rateDownload,omitempty"`
	RateUpload     int64  `json:"rateUpload,omitempty"`
	ETA            int    `json:"eta"`
	PeersConnected int    `json:"peersConnected,omitempty"`
	Error          string `json:"error,omitempty"`
	Live           bool   `json:"live"`
	// Gone is true when Transmission is reachable but no longer has this torrent.
	Gone bool `json:"gone,omitempty"`
}

func (a *API) ListDownloads(c *fiber.Ctx) error {
	live, liveOK := a.syncTransmissionProgress(c.Context())
	rows, err := a.Store.ListDownloads(200)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	out := make([]downloadView, 0, len(rows))
	for _, row := range rows {
		v := downloadView{Download: row, ETA: -1}
		hash := rowHash(row)
		if t, ok := live[hash]; ok && hash != "" {
			v.Live = true
			if _, prep := a.preparing.Load(hash); prep {
				v.Status = "preparing"
			}
			v.SizeWhenDone = t.SizeWhenDone
			v.RateDownload = t.RateDownload
			v.RateUpload = t.RateUpload
			v.ETA = t.ETA
			v.PeersConnected = t.PeersConnected
			if t.Error != 0 {
				v.Error = t.ErrorString
			}
		} else if liveOK && row.TransmissionID != 0 || liveOK && hash != "" {
			v.Gone = true
			if row.Status != "complete" {
				v.Status = "missing"
			}
		}
		out = append(out, v)
	}
	return c.JSON(fiber.Map{"downloads": out})
}

func downloadStatus(t transmission.Torrent) string {
	switch {
	case t.PercentDone >= 1:
		return "complete"
	case t.Error != 0:
		return "error"
	case t.Status == 0:
		return "paused"
	default:
		return "downloading"
	}
}

// syncTransmissionProgress refreshes stored progress and returns live torrents keyed by Transmission id.
// ok is false when Transmission is not configured or unreachable. Results are cached briefly so many
// open tabs cost one Transmission call, and only tracked torrents are requested.
func (a *API) syncTransmissionProgress(ctx context.Context) (map[string]transmission.Torrent, bool) {
	if a.Transmission == nil || !a.Transmission.Configured() {
		return nil, false
	}
	a.liveMu.Lock()
	defer a.liveMu.Unlock()
	if time.Since(a.liveFetched) < liveCacheTTL {
		return a.liveCache, a.liveOK
	}

	rows, err := a.Store.ListDownloads(500)
	if err != nil {
		return a.liveCache, a.liveOK
	}
	rows, reachable := a.healMissingHashes(ctx, rows)
	if !reachable {
		a.liveCache, a.liveOK, a.liveFetched = nil, false, time.Now()
		return nil, false
	}

	// Torrents are addressed by info hash: Transmission ids can change when the daemon restarts.
	var refs []transmission.Ref
	for _, row := range rows {
		if h := rowHash(row); h != "" {
			refs = append(refs, h)
		}
	}
	byID := map[string]transmission.Torrent{}
	if len(refs) > 0 {
		torrents, err := a.Transmission.ListTorrentsByRef(ctx, refs)
		if err != nil {
			a.liveCache, a.liveOK, a.liveFetched = nil, false, time.Now()
			return nil, false
		}
		for _, t := range torrents {
			byID[strings.ToLower(t.HashString)] = t
		}
	}
	for _, row := range rows {
		hash := rowHash(row)
		t, ok := byID[hash]
		if !ok || hash == "" {
			continue
		}
		status := downloadStatus(t)
		if _, prep := a.preparing.Load(hash); prep {
			status = "preparing"
		}
		pct := t.PercentDone * 100
		if row.Status == status && row.PercentDone == pct && row.TransmissionID == t.ID {
			continue
		}
		_ = a.Store.UpdateProgress(row.ID, pct, status)
	}
	a.liveCache, a.liveOK, a.liveFetched = byID, true, time.Now()
	return byID, true
}

// healMissingHashes gives rows created without an info hash one, when Transmission still has a
// torrent with the stored id and a matching name. Rows that cannot be matched stay hashless and are
// reported as gone, since they can no longer be tied to a torrent safely.
func (a *API) healMissingHashes(ctx context.Context, rows []store.Download) ([]store.Download, bool) {
	need := false
	for _, r := range rows {
		if rowHash(r) == "" && r.TransmissionID != 0 {
			need = true
			break
		}
	}
	if !need {
		return rows, true
	}
	all, err := a.Transmission.ListTorrents(ctx)
	if err != nil {
		return rows, false
	}
	byID := make(map[int]transmission.Torrent, len(all))
	for _, t := range all {
		byID[t.ID] = t
	}
	for i, r := range rows {
		if rowHash(r) != "" || r.TransmissionID == 0 {
			continue
		}
		t, ok := byID[r.TransmissionID]
		if !ok || !namesMatch(r.Title, t.Name) {
			continue
		}
		h := strings.ToLower(t.HashString)
		if err := a.Store.SetInfoHash(r.ID, h); err == nil {
			rows[i].InfoHash = h
		}
	}
	return rows, true
}

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

func nameTokens(s string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, t := range nonAlnum.Split(strings.ToLower(s), -1) {
		if len(t) >= 2 {
			out[t] = struct{}{}
		}
	}
	return out
}

// namesMatch is true when most words of the shorter name appear in the other.
func namesMatch(a, b string) bool {
	ta, tb := nameTokens(a), nameTokens(b)
	if len(ta) == 0 || len(tb) == 0 {
		return false
	}
	if len(ta) > len(tb) {
		ta, tb = tb, ta
	}
	common := 0
	for t := range ta {
		if _, ok := tb[t]; ok {
			common++
		}
	}
	return float64(common)/float64(len(ta)) >= 0.7
}

func (a *API) invalidateLive() {
	a.liveMu.Lock()
	a.liveFetched = time.Time{}
	a.liveMu.Unlock()
}

func (a *API) downloadForAction(c *fiber.Ctx) (*store.Download, error) {
	id, err := c.ParamsInt("id")
	if err != nil || id <= 0 {
		return nil, fiber.NewError(fiber.StatusBadRequest, "invalid download id")
	}
	if a.Transmission == nil || !a.Transmission.Configured() {
		return nil, fiber.NewError(fiber.StatusServiceUnavailable, "transmission is not configured")
	}
	row, err := a.Store.GetDownload(int64(id))
	if err != nil {
		return nil, fiber.NewError(fiber.StatusNotFound, "download not found")
	}
	return row, nil
}

// DownloadFiles lists a download's files with progress, read live from Transmission.
func (a *API) DownloadFiles(c *fiber.Ctx) error {
	row, err := a.downloadForAction(c)
	if err != nil {
		return err
	}
	hash := rowHash(*row)
	if hash == "" {
		return c.JSON(fiber.Map{"files": []transmission.TorrentFile{}})
	}
	files, err := a.Transmission.Files(c.Context(), hash)
	if err != nil {
		return fiber.NewError(fiber.StatusBadGateway, err.Error())
	}
	return c.JSON(fiber.Map{"files": files})
}

func (a *API) PauseDownload(c *fiber.Ctx) error {
	row, err := a.downloadForAction(c)
	if err != nil {
		return err
	}
	hash := rowHash(*row)
	if hash == "" {
		return fiber.NewError(fiber.StatusConflict, "this download has no info hash, so it cannot be controlled safely; remove it and queue it again")
	}
	if err := a.Transmission.Pause(c.Context(), hash); err != nil {
		return fiber.NewError(fiber.StatusBadGateway, err.Error())
	}
	_ = a.Store.UpdateProgress(row.ID, row.PercentDone, "paused")
	a.invalidateLive()
	return c.JSON(fiber.Map{"ok": true})
}

func (a *API) ResumeDownload(c *fiber.Ctx) error {
	row, err := a.downloadForAction(c)
	if err != nil {
		return err
	}
	hash := rowHash(*row)
	if hash == "" {
		return fiber.NewError(fiber.StatusConflict, "this download has no info hash, so it cannot be controlled safely; remove it and queue it again")
	}
	if err := a.Transmission.Resume(c.Context(), hash); err != nil {
		return fiber.NewError(fiber.StatusBadGateway, err.Error())
	}
	_ = a.Store.UpdateProgress(row.ID, row.PercentDone, "downloading")
	a.invalidateLive()
	return c.JSON(fiber.Map{"ok": true})
}

// RemoveDownload removes the job from MusiX and Transmission; deleteData=1 also deletes files.
func (a *API) RemoveDownload(c *fiber.Ctx) error {
	row, err := a.downloadForAction(c)
	if err != nil {
		return err
	}
	// Only addressed by info hash: a stored Transmission id may belong to a different torrent after a
	// daemon restart, and removing that one (possibly with its files) would be destructive.
	if hash := rowHash(*row); hash != "" {
		if err := a.Transmission.Remove(c.Context(), hash, c.QueryBool("deleteData", false)); err != nil {
			// Already gone from Transmission is fine; anything else should be reported.
			if left, lerr := a.Transmission.ListTorrentsByRef(c.Context(), []transmission.Ref{hash}); lerr != nil || len(left) > 0 {
				return fiber.NewError(fiber.StatusBadGateway, err.Error())
			}
		}
	}
	a.invalidateLive()
	if _, err := a.Store.DeleteDownload(row.ID); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"removed": true})
}

func (a *API) TestSettings(c *fiber.Ctx) error {
	var body settings.TestRequest
	if err := c.BodyParser(&body); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid json body")
	}
	return c.JSON(a.Settings.TestConnection(c.Context(), body))
}
