package ocr

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.max-b.buf.Len() {
		return 0, errInvalid
	}
	return b.buf.Write(p)
}

func discoverTesseract(ctx context.Context) (string, string) {
	exe, err := exec.LookPath("tesseract")
	if err != nil || !filepath.IsAbs(exe) {
		return "", ""
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--list-langs")
	hideWindow(cmd)
	cmd.WaitDelay = time.Second
	out := &limitedBuffer{max: 64 << 10}
	cmd.Stdout = out
	if cmd.Run() != nil {
		return "", ""
	}
	installed := strings.Fields(out.buf.String())
	langs := []string{}
	for _, lang := range []string{"vie", "eng"} {
		if slices.Contains(installed, lang) {
			langs = append(langs, lang)
		}
	}
	if len(langs) == 0 {
		return "", ""
	}
	return exe, strings.Join(langs, "+")
}

func (e *Engine) tesseract(ctx context.Context, im *image.Gray) (Scan, error) {
	if err := ctx.Err(); err != nil {
		return Scan{}, err
	}
	var input bytes.Buffer
	defer func() { clear(input.Bytes()) }()
	if err := png.Encode(&input, im); err != nil {
		return Scan{}, err
	}
	cmd := exec.CommandContext(ctx, e.executable, "stdin", "stdout", "-l", e.languages, "tsv")
	hideWindow(cmd)
	cmd.WaitDelay = time.Second
	// Keep a separate reader so input.Bytes() still spans all encoded pixels
	// when the buffer is wiped. A failed command must not surface stderr text.
	cmd.Stdin = bytes.NewReader(input.Bytes())
	output := &limitedBuffer{max: 4 << 20}
	defer func() { clear(output.buf.Bytes()) }()
	cmd.Stdout = output
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return Scan{}, ctx.Err()
		}
		return Scan{}, errors.New("local OCR process failed")
	}
	return parseTSV(output.buf.Bytes(), im.Bounds())
}

func parseTSV(data []byte, bounds image.Rectangle) (Scan, error) {
	s := bufio.NewScanner(bytes.NewReader(data))
	if !s.Scan() || !strings.HasPrefix(s.Text(), "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext") {
		return Scan{}, errInvalid
	}
	result := Scan{Width: bounds.Dx(), Height: bounds.Dy()}
	var lineID string
	var words, letters int
	for s.Scan() {
		row := strings.SplitN(s.Text(), "\t", 12)
		if len(row) != 12 || row[0] != "5" {
			continue
		}
		text := strings.TrimSpace(row[11])
		if text == "" {
			continue
		}
		var n [4]int
		valid := true
		for j := range n {
			v, err := strconv.Atoi(row[j+6])
			if err != nil || v < 0 || v > maxDimension {
				valid = false
				break
			}
			n[j] = v
		}
		if !valid {
			continue
		}
		box := image.Rect(n[0], n[1], n[0]+n[2], n[1]+n[3]).Intersect(bounds)
		if box.Empty() {
			continue
		}
		words++
		letters += len(text)
		if words > maxWords || letters > maxTextBytes {
			return Scan{}, errInvalid
		}
		id := strings.Join(row[1:5], "\t")
		if id != lineID || len(result.Lines) == 0 {
			result.Lines = append(result.Lines, nil)
			lineID = id
		}
		k := len(result.Lines) - 1
		result.Lines[k] = append(result.Lines[k], Word{Text: text, Box: box})
	}
	if s.Err() != nil {
		return Scan{}, errInvalid
	}
	for i := range result.Lines {
		spaced(result.Lines[i], "")
	}
	return result, nil
}
