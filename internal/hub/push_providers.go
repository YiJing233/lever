package hub

import (
	"context"

	"lever/internal/pushclient"
)

func (h *Hub) ConfigurePush(ctx context.Context, path string) error {
	d, err := pushclient.Load(ctx, path)
	if err != nil {
		return err
	}
	h.push = d
	return nil
}
