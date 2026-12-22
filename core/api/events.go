package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
)

func unmarshal(b []byte, out any) error {
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("the server's answer cannot be read: %w", err)
	}
	return nil
}

// Event is a hint that something changed. Its content is never trusted or shown: the app fetches
// what changed through the same checks as everything else.
type Event struct {
	Type   string `json:"t"`
	RoomID string `json:"room"`
}

// Listen reports events until ctx ends or the connection drops. ready is called once connected.
func (c *Client) Listen(ctx context.Context, ready func(), on func(Event)) error {
	dialCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	ws, _, err := websocket.Dial(dialCtx, "ws"+strings.TrimPrefix(c.Origin, "http")+"/api/v1/ws", &websocket.DialOptions{
		HTTPClient: c.http,
		HTTPHeader: http.Header{"Authorization": {"Bearer " + c.token}, "User-Agent": {userAgent}},
	})
	if err != nil {
		return unreachable(err)
	}
	defer ws.CloseNow()
	ws.SetReadLimit(4 * mib)
	ready()
	go func() { // a dead connection must not look like a quiet one
		for {
			select {
			case <-ctx.Done():
				ws.CloseNow()
				return
			case <-time.After(45 * time.Second):
			}
			pingCtx, stop := context.WithTimeout(ctx, 20*time.Second)
			err := ws.Ping(pingCtx)
			stop()
			if err != nil {
				ws.CloseNow()
				return
			}
		}
	}()
	for {
		_, raw, err := ws.Read(ctx)
		if err != nil {
			return unreachable(err)
		}
		var ev Event
		if json.Unmarshal(raw, &ev) == nil && ev.Type != "" {
			on(ev)
		}
	}
}
