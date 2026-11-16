package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

type Guest struct {
	Event    string `json:"event"`
	Provider string `json:"provider"`
	Email    string `json:"email"`
	Name     string `json:"name"`
	MAC      string `json:"mac"`
	IP       string `json:"ip"`
	New      bool   `json:"new"`
	Time     string `json:"time"`
}

type HA struct {
	url    string
	client *http.Client
}

func NewHA(url string) *HA {
	return &HA{url: url, client: &http.Client{Timeout: 5 * time.Second}}
}

func (h *HA) Enabled() bool { return h != nil && h.url != "" }

func (h *HA) GuestPending(ctx context.Context, g Guest) error {
	if !h.Enabled() {
		return nil
	}
	g.Event = "guest_pending"
	g.Time = time.Now().Format(time.RFC3339)
	b, err := json.Marshal(g)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		return fmt.Errorf("home assistant webhook: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("home assistant webhook: %s", resp.Status)
	}
	return nil
}
