package desktop

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Requires the approved components to already exist. Only a disposable
// synthetic file and a dummy value reach the signed vendor reader.
func TestInstalledV1ReaderReadOnly(t *testing.T) {
	if os.Getenv("TEST_INSTALLED_V1_READER") != "1" {
		t.Skip("opt-in installed reader")
	}
	bin, addon, err := installedV1Reader()
	if err != nil {
		t.Fatal("no approved V1 reader")
	}
	for _, format := range []int{1, 0} {
		t.Run(string(rune('0'+format)), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			p, err := launchV1Reader(ctx, bin, addon, v1Adapter)
			if err != nil {
				t.Fatal("reader did not initialize")
			}
			defer p.close()
			dir := t.TempDir()
			input := filepath.Join(dir, "sample.enc")
			if err := os.WriteFile(input, []byte("not a transfer package"), 0600); err != nil {
				t.Fatal(err)
			}
			err = p.unpack(ctx, input, filepath.Join(dir, "out"), format, bytes.Repeat([]byte{0x71}, 32), nil)
			var stage *TransferError
			if err == nil || !errors.As(err, &stage) || strings.Contains(err.Error(), dir) {
				t.Fatal("malformed package was not safely rejected")
			}
			t.Logf("installed reader ready format=%d safely_rejected=%s", format, stage.Code)
		})
	}
}

func TestV1AdapterContract(t *testing.T) {
	if runtime.GOOS != "windows" || os.Getenv("TEST_INSTALLED_V1_READER") != "1" {
		t.Skip("opt-in installed runtime")
	}
	bin, _, err := installedV1Reader()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	addon := filepath.Join(dir, "fixture.cjs")
	sample := `"use strict";
const fs=require("node:fs");
exports.decompressAndDecryptDb_V2=(i,o,k,cb)=>{
 if (k!=="DEADBEAF" || !fs.existsSync(o)) return {result:1};
 cb();cb();return {result:0};
};
exports.decompressAndDecryptDb=(i,o,k)=>{fs.writeFileSync(o,Buffer.alloc(100));return {result:k==="3q2+rw=="?0:1};};
exports.parseBinNet=b=>({result:0,data:{index:b[0]}});
`
	if err = os.WriteFile(addon, []byte(sample), 0600); err != nil {
		t.Fatal(err)
	}
	for _, format := range []int{0, 1} {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		p, err := launchV1Reader(ctx, bin, addon, v1Adapter)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		progress := 0
		err = p.unpack(ctx, filepath.Join(dir, "dummy"), filepath.Join(dir, "out"+string(rune('0'+format))), format, []byte{222, 173, 190, 175}, func(n int) { progress = n })
		if err != nil || progress != 2*format {
			p.close()
			cancel()
			t.Fatalf("adapter contract %d: %v, progress %d", format, err, progress)
		}
		data, err := p.parse(ctx, [][]byte{{1}, nil, {3}})
		p.close()
		cancel()
		if err != nil || len(data) != 3 || string(data[0]) != `{"index":1}` || string(data[1]) != "null" || string(data[2]) != `{"index":3}` {
			t.Fatalf("attachment order not preserved: %v", err)
		}
	}
}

func TestV1WorkerRejectsUnexpectedResponses(t *testing.T) {
	for _, raw := range []string{"", "not-json\n", `{"error":"open","code":7,"extra":"sensitive"}`, `{"progress":11}`, `{"ok":false}`} {
		p := &v1Process{out: bufio.NewScanner(strings.NewReader(raw))}
		_, err := p.reply(t.Context(), nil)
		if err == nil || strings.Contains(err.Error(), "sensitive") {
			t.Fatal("unvalidated reader response")
		}
	}
}

func TestV1ReaderIdleDeadline(t *testing.T) {
	if runtime.GOOS != "windows" || os.Getenv("TEST_INSTALLED_V1_READER") != "1" {
		t.Skip("opt-in installed runtime")
	}
	bin, _, err := installedV1Reader()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	p, err := launchV1Reader(ctx, bin, "unused", `process.stdout.write('{"ok":true}\n');process.stdin.resume();`)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	p.maxIdle = 125 * time.Millisecond
	_, err = p.request(ctx, struct{}{}, nil)
	if err == nil || ctx.Err() != nil || !strings.Contains(err.Error(), "V1 reader timeout") {
		t.Fatalf("reader did not report its own timeout: %v", err)
	}
}
