package ocr

import (
	"context"
	"errors"
	"image"
	"image/color"
	"strings"
	"testing"
)

func TestPrepareNonZeroOriginAndAlpha(t *testing.T) {
	src := image.NewNRGBA(image.Rect(-3, 4, 8, 11))
	src.SetNRGBA(2, 7, color.NRGBA{A: 255})
	cut := src.SubImage(image.Rect(1, 6, 5, 8)).(*image.NRGBA)
	im, err := prepare(cut, 0)
	if err != nil || im.Rect != image.Rect(0, 0, 4, 2) || im.Stride != 4 || len(im.Pix) != 8 || im.GrayAt(1, 1).Y != 0 || im.GrayAt(0, 0).Y != 255 {
		t.Fatalf("gray bounds, stride or alpha: %v, %v", im, err)
	}
	clear(im.Pix)
	if src.NRGBAAt(2, 7).A != 255 {
		t.Fatal("worker cleared live source")
	}
	for _, v := range []struct {
		w, h, limit int
		want        image.Point
	}{
		{2000, 801, 1280, image.Pt(1280, 513)},
		{801, 2000, 1280, image.Pt(513, 1280)},
		{12000, 1, 0, image.Pt(maxDimension, 1)},
		{12, 6, 90, image.Pt(12, 6)},
		{3, 2, 1, image.Pt(1, 1)},
	} {
		got, err := prepare(image.NewNRGBA(image.Rect(0, 0, v.w, v.h)), v.limit)
		if err != nil || got.Rect.Size() != v.want {
			t.Fatalf("size %v got %v %v", v, got.Rect, err)
		}
	}
	if _, err = prepare(nil, 55); err == nil {
		t.Fatal("accepted nil frame")
	}
}

func TestLocalOCRTextAndBoxes(t *testing.T) {
	header := "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\r\n"
	data := header +
		"4\t1\t1\t1\t1\t0\t1\t1\t1\t1\t-1\t\r\n" +
		"5\t1\t1\t1\t1\t1\t2\t2\t3\t5\t89\tTiếng\r\n" +
		"5\t1\t1\t1\t1\t2\t7\t2\t5\t5\t89\tViệt\r\n" +
		"5\t1\t1\t1\t2\t1\t-7\t8\t15\t6\t89\tbad\n" +
		"5\t1\t1\t1\t2\t1\t7\t8\t15\t6\t89\tđẹp\n"
	got, err := parseTSV([]byte(data), image.Rect(0, 0, 20, 10))
	if err != nil || len(got.Lines) != 2 || len(got.Lines[0]) != 2 || len(got.Lines[1]) != 1 || got.Lines[0][0].Text+got.Lines[0][1].Text != "Tiếng Việt" || got.Lines[1][0].Box != image.Rect(7, 8, 20, 10) {
		t.Fatalf("TSV: %+v %v", got, err)
	}
	words := spaced([]Word{{Text: "日"}, {Text: "本"}, {Text: "語"}}, "日本語")
	if words[0].Text != "日" || words[1].Text != "本" {
		t.Fatal("inserted spurious spaces")
	}
	if _, err := parseTSV([]byte("invalid"), image.Rect(0, 0, 5, 5)); err == nil {
		t.Fatal("accepted invalid output")
	}
	out := &limitedBuffer{max: 4}
	if _, err := out.Write([]byte(strings.Repeat("a", 5))); err == nil || out.buf.Len() != 0 {
		t.Fatal("output limit")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (*Engine)(nil).Recognize(ctx, nil, 0); !errors.Is(err, context.Canceled) {
		t.Fatal("must cancel before touching frame")
	}
	if _, err := (*Engine)(nil).Recognize(t.Context(), nil, 0); !errors.Is(err, ErrUnavailable) {
		t.Fatal("unavailable engine")
	}
}
