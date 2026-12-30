package main

import (
	"context"
	"errors"
	"image"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPhotoOCRNeverBlocksPaintOrLeaksAcrossSlides(t *testing.T) {
	v, _, wg := photoNeighborFixture(t)
	old := photoViewerOCRFn
	defer func() { photoViewerOCRFn = old }()
	v.lastPixels = image.NewNRGBA(image.Rect(0, 0, 8, 8))
	v.lastPixels.Pix[0] = 91
	var calls atomic.Int32
	started := make(chan struct{}, 2)
	done := make(chan byte, 1)
	photoViewerOCRFn = func(ctx context.Context, im *image.NRGBA) (string, error) {
		calls.Add(1)
		started <- struct{}{}
		select {
		case <-ctx.Done():
			done <- im.Pix[0]
		case <-time.After(2 * time.Second):
			return "", errors.New("viewer blocked the SDL thread")
		}
		return "result for previous photo", nil
	}
	begin := time.Now()
	v.runOCR()
	v.runOCR()
	if time.Since(begin) > 500*time.Millisecond {
		t.Fatal("OCR ran inline")
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("no worker")
	}
	if v.pollOCR() || !v.toolbar()[3].disabled || calls.Load() != 1 {
		t.Fatal("OCR reentered or blocked the viewer")
	}
	v.lastPixels.Pix[0] = 12
	v.cleanupResources()
	wg.Wait()
	select {
	case b := <-done:
		if b != 91 {
			t.Fatal("worker observed a live or wiped frame")
		}
	default:
		t.Fatal("worker was not cancelled")
	}
	if v.pollOCR() || modalTitle != "" {
		t.Fatal("closed viewer surfaced a stale result")
	}
}

func TestPhotoOCRResultCannotReplaceAnotherModal(t *testing.T) {
	v, _, wg := photoNeighborFixture(t)
	old := photoViewerOCRFn
	defer func() { photoViewerOCRFn = old }()
	v.lastPixels = image.NewNRGBA(image.Rect(0, 0, 8, 8))
	photoViewerOCRFn = func(ctx context.Context, im *image.NRGBA) (string, error) { return "delayed result", nil }
	v.runOCR()
	confirm("Other", "keep", nil)
	wg.Wait()
	if !v.pollOCR() || modalTitle != "Other" || modalText != "keep" || v.ocr != nil {
		t.Fatal("unrelated dialog lost")
	}
	modalTitle, modalText = "", ""
	v.runOCR()
	wg.Wait()
	online = nil
	v.pollOCR()
	if modalTitle != "" || v.ocr != nil {
		t.Fatal("account change exposed old result")
	}
}

func TestPhotoOCRReportsFailureWithoutReturningCaption(t *testing.T) {
	v, _, wg := photoNeighborFixture(t)
	old := photoViewerOCRFn
	defer func() { photoViewerOCRFn = old }()
	v.lastPixels = image.NewNRGBA(image.Rect(0, 0, 8, 8))
	v.entry.caption = "not recognized pixels"
	photoViewerOCRFn = func(ctx context.Context, im *image.NRGBA) (string, error) { return "", context.DeadlineExceeded }
	v.runOCR()
	wg.Wait()
	if !v.pollOCR() || !strings.Contains(modalText, "Hết thời gian") || strings.Contains(modalText, v.entry.caption) || modalAction != nil {
		t.Fatal("failure presented the caption as OCR text")
	}
}
