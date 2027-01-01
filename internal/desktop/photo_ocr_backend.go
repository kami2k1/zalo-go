package desktop

import (
	"context"
	"image"
	"sync"
	"sync/atomic"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"zalo-go/internal/ocr"
)

type photoOCRWord = ocr.Word
type photoOCRScan = ocr.Scan

var photoLocalOCR struct {
	once   sync.Once
	engine atomic.Pointer[ocr.Engine]
}

// An engine is process-wide. Configuration, frames and text are per account.
func preparePhotoOCR() {
	photoLocalOCR.once.Do(func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			photoLocalOCR.engine.Store(ocr.Discover(ctx))
			wakeUI()
		}()
	})
}

func photoOCRAvailable() bool { return photoLocalOCR.engine.Load() != nil }

func viewerOCRConfig() zalo.PhotoOCRConfig {
	var c *zalo.Client
	if online != nil {
		c = online.c
	}
	return c.PhotoOCRConfig()
}

func photoOCRSettings() (enabled bool, maxEntries int, copySelected bool) {
	cfg := viewerOCRConfig()
	return cfg.Enabled, min(256, cfg.CacheEntries), cfg.CopySelected
}

func photoOCRMaxPixels() int { return viewerOCRConfig().MaxPixels }

type photoOCRPolicyKey struct{}

// Read the current account on SDL. The worker never dereferences online.
func withPhotoOCRPolicy(ctx context.Context) context.Context {
	return context.WithValue(ctx, photoOCRPolicyKey{}, photoOCRMaxPixels())
}

func scanPhotoOCR(ctx context.Context, im *image.NRGBA) (photoOCRScan, error) {
	limit, ok := ctx.Value(photoOCRPolicyKey{}).(int)
	if !ok {
		limit = 1280
	}
	return photoLocalOCR.engine.Load().Recognize(ctx, im, limit)
}
