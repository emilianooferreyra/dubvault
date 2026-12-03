package playback

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ErrNoStream means the item does not exist or has not been transcoded yet.
var ErrNoStream = errors.New("no stream for item")

// Store is the subset of the generated queries playback needs.
type Store interface {
	GetAssetManifest(ctx context.Context, itemID uuid.UUID) (string, error)
}

// StreamInfo is what GET /items/{id}/stream returns.
type StreamInfo struct {
	Type        string    `json:"type"`
	ManifestURL string    `json:"manifest_url"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type Service struct {
	store   Store
	signer  *Signer
	baseURL string
}

// NewService builds absolute media URLs on baseURL (PUBLIC_BASE_URL), because
// a mobile player needs a full URL, not a path.
func NewService(store Store, signer *Signer, baseURL string) *Service {
	return &Service{store: store, signer: signer, baseURL: strings.TrimRight(baseURL, "/")}
}

// Stream signs a manifest URL for itemID:
// {base}/media/{token}/{exp}/{item_id}/master.m3u8.
func (s *Service) Stream(ctx context.Context, itemID uuid.UUID) (StreamInfo, error) {
	manifest, err := s.store.GetAssetManifest(ctx, itemID)
	if errors.Is(err, pgx.ErrNoRows) {
		return StreamInfo{}, ErrNoStream
	}
	if err != nil {
		return StreamInfo{}, fmt.Errorf("get asset: %w", err)
	}
	// The token covers {item_id}, and /media serves only that item's folder,
	// so a manifest stored elsewhere could never be served.
	if !strings.HasPrefix(manifest, itemID.String()+"/") {
		return StreamInfo{}, fmt.Errorf("asset %s: manifest %q is outside the item folder", itemID, manifest)
	}

	token, exp := s.signer.Sign(itemID)
	return StreamInfo{
		Type:        "hls",
		ManifestURL: s.baseURL + "/media/" + token + "/" + strconv.FormatInt(exp.Unix(), 10) + "/" + manifest,
		ExpiresAt:   exp,
	}, nil
}
