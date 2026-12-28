package settings

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dx616b/musicx/internal/jackett"
	"github.com/dx616b/musicx/internal/prowlarr"
	"github.com/dx616b/musicx/internal/transmission"
)

// TestRequest checks one integration with the values currently typed in the form.
// Blank secrets fall back to the stored ones.
type TestRequest struct {
	Service  string `json:"service"`
	URL      string `json:"url"`
	APIKey   string `json:"apiKey"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type TestResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

func (m *Manager) TestConnection(ctx context.Context, req TestRequest) TestResult {
	m.mu.RLock()
	stored := cloneConfig(m.cfg)
	m.mu.RUnlock()

	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	url := strings.TrimSpace(req.URL)
	if url == "" {
		return TestResult{Message: "URL is required"}
	}

	switch strings.ToLower(req.Service) {
	case "prowlarr":
		key := strings.TrimSpace(req.APIKey)
		if key == "" {
			key = stored.Prowlarr.APIKey
		}
		if key == "" {
			return TestResult{Message: "API key is required"}
		}
		pr := prowlarr.New(url, key, nil)
		if pr == nil {
			return TestResult{Message: "invalid URL or API key"}
		}
		list, err := pr.GetAllIndexers(ctx)
		if err != nil {
			return TestResult{Message: err.Error()}
		}
		return TestResult{OK: true, Message: fmt.Sprintf("Connected, %d indexers", len(list))}
	case "jackett":
		key := strings.TrimSpace(req.APIKey)
		if key == "" {
			key = stored.Jackett.APIKey
		}
		if key == "" {
			return TestResult{Message: "API key is required"}
		}
		jk := jackett.New(url, key, nil)
		if jk == nil {
			return TestResult{Message: "invalid URL or API key"}
		}
		list, err := jk.ListIndexers(ctx, true)
		if err != nil {
			return TestResult{Message: err.Error()}
		}
		return TestResult{OK: true, Message: fmt.Sprintf("Connected, %d configured indexers", len(list))}
	case "transmission":
		pass := req.Password
		if pass == "" {
			pass = stored.Transmission.Password
		}
		user := strings.TrimSpace(req.Username)
		tx := transmission.New(url, user, pass)
		ver, err := tx.Ping(ctx)
		if err != nil {
			return TestResult{Message: err.Error()}
		}
		if ver == "" {
			return TestResult{OK: true, Message: "Connected"}
		}
		return TestResult{OK: true, Message: "Connected, Transmission " + ver}
	}
	return TestResult{Message: "unknown service"}
}
