package desktop

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

//go:embed transfer_v1_worker.js
var v1Adapter string

var errV1ReaderUnavailable = errors.New("installed V1 reader unavailable")

// A private pipe lives only for the authenticated phone transfer. The
// adapter never receives the account login, cookie, RSA key or archive key.
type v1Reader interface {
	unpack(context.Context, string, string, int, []byte, func(int)) error
	parse(context.Context, [][]byte) ([]json.RawMessage, error)
	close()
}

type v1Process struct {
	cmd     *exec.Cmd
	in      io.WriteCloser
	out     *bufio.Scanner
	cancel  context.CancelFunc
	release func()
	maxIdle time.Duration
}

type v1Reply struct {
	OK       bool              `json:"ok"`
	Progress int               `json:"progress"`
	Count    int               `json:"count"`
	Error    string            `json:"error"`
	Code     int               `json:"code"`
	Items    []json.RawMessage `json:"items"`
}

func newV1Reader(ctx context.Context) (v1Reader, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bin, addon, err := installedV1Reader()
	if err != nil {
		return nil, errV1ReaderUnavailable
	}
	return launchV1Reader(ctx, bin, addon, v1Adapter)
}

func launchV1Reader(ctx context.Context, bin, addon, script string) (*v1Process, error) {
	worker, cancel := context.WithCancel(ctx)
	cmd := mediaCommand(worker, bin, "--max-old-space-size=192", "--no-warnings", "--input-type=commonjs", "-e", script, addon)
	// Discard native debug output and inherit no bootstrap scripts, proxies,
	// TLS overrides, login data or unrelated app environment.
	cmd.Dir = filepath.Dir(bin)
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "WINDIR=" + os.Getenv("WINDIR")}
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, errV1ReaderUnavailable
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		cancel()
		return nil, errV1ReaderUnavailable
	}
	if err = cmd.Start(); err != nil {
		_ = in.Close()
		_ = out.Close()
		cancel()
		return nil, errV1ReaderUnavailable
	}
	release, err := bindV1Child(cmd)
	if err != nil {
		cancel()
		_ = in.Close()
		_ = out.Close()
		_ = cmd.Wait()
		return nil, errV1ReaderUnavailable
	}
	p := &v1Process{cmd: cmd, in: in, out: bufio.NewScanner(out), cancel: cancel, release: release, maxIdle: 5 * time.Minute}
	p.out.Buffer(make([]byte, 64<<10), (8<<20)+1)
	timer := time.AfterFunc(12*time.Second, cancel)
	_, err = p.reply(ctx, nil)
	if !timer.Stop() || err != nil {
		p.close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errV1ReaderUnavailable
	}
	return p, nil
}

func (p *v1Process) close() {
	p.cancel()
	_ = p.in.Close()
	_ = p.cmd.Wait()
	p.release()
}

func v1StageError(code TransferErrorCode, detail string) error {
	return &TransferError{Code: code, Message: detail}
}

func (p *v1Process) reply(ctx context.Context, progress func(int)) (v1Reply, error) {
	for p.out.Scan() {
		if ctx.Err() != nil {
			return v1Reply{}, ctx.Err()
		}
		var r v1Reply
		line := p.out.Bytes()
		err := json.Unmarshal(line, &r)
		clear(line)
		if err != nil {
			break
		}
		if r.Progress > 0 && progress != nil {
			progress(r.Progress)
			continue
		}
		if r.Error == "size" {
			return v1Reply{}, v1StageError(TransferErrSizeLimit, "V1 attachment over limit")
		}
		if r.Error == "open" {
			return v1Reply{}, v1StageError(TransferErrDecryptFailed, "V1 reader open failed "+strconv.Itoa(r.Code))
		}
		if !r.OK || r.Error != "" {
			break
		}
		return r, nil
	}
	if ctx.Err() != nil {
		return v1Reply{}, ctx.Err()
	}
	return v1Reply{}, v1StageError(TransferErrPayloadInvalid, "V1 reader response invalid")
}

func (p *v1Process) request(ctx context.Context, req any, progress func(int)) (result v1Reply, resultErr error) {
	if ctx.Err() != nil {
		return v1Reply{}, ctx.Err()
	}
	line, err := json.Marshal(req)
	if err != nil || len(line) > 8<<20 {
		clear(line)
		return v1Reply{}, v1StageError(TransferErrSizeLimit, "V1 attachment over limit")
	}
	// Arm before the write too. A stalled native reader can block either
	// end of the pipe. Count only increasing native progress as activity.
	stopOnCancel := context.AfterFunc(ctx, p.cancel)
	timer := time.AfterFunc(p.maxIdle, p.cancel)
	defer func() {
		stopOnCancel()
		if !timer.Stop() && ctx.Err() == nil {
			result, resultErr = v1Reply{}, v1StageError(TransferErrPayloadInvalid, "V1 reader timeout")
		}
		if ctx.Err() != nil {
			result, resultErr = v1Reply{}, ctx.Err()
		}
	}()
	if progress != nil {
		report, last := progress, 0
		progress = func(n int) {
			if n > last && n <= 1_000_000 {
				last = n
				if timer.Stop() {
					timer.Reset(p.maxIdle)
				}
				report(n)
			}
		}
	}
	_, err = p.in.Write(line)
	clear(line)
	if err == nil {
		_, err = io.WriteString(p.in, "\n")
	}
	if err != nil {
		if ctx.Err() != nil {
			return v1Reply{}, ctx.Err()
		}
		return v1Reply{}, v1StageError(TransferErrPayloadInvalid, "V1 reader response invalid")
	}
	return p.reply(ctx, progress)
}

func (p *v1Process) unpack(ctx context.Context, input, output string, format int, key []byte, progress func(int)) error {
	if format < 0 || format > 1 || !filepath.IsAbs(input) || !filepath.IsAbs(output) || filepath.Dir(input) != filepath.Dir(output) || len(key) == 0 || len(key) > 64 {
		return v1StageError(TransferErrPayloadInvalid, "V1 reader input invalid")
	}
	req := struct {
		Op     string `json:"op"`
		Input  string `json:"input"`
		Output string `json:"output"`
		Format int    `json:"format"`
		Key    []byte `json:"key"`
	}{"open", input, output, format, key}
	r, err := p.request(ctx, req, progress)
	if err == nil {
		// Some older readers report success without producing a database
		// for a truncated file. Never acknowledge a missing or empty result.
		st, statErr := os.Lstat(output)
		if statErr != nil || st.Mode()&os.ModeSymlink != 0 ||
			format == 0 && (!st.Mode().IsRegular() || st.Size() < 100) ||
			format == 1 && !st.IsDir() {
			return v1StageError(TransferErrPayloadInvalid, "V1 reader output invalid")
		}
	}
	if err == nil && r.Count > 0 && progress != nil {
		progress(r.Count)
	}
	return err
}

// Send a bounded collection at a time and require an exact result for each
// input. Dropping a failed attachment would shift data into another message.
func (p *v1Process) parse(ctx context.Context, blobs [][]byte) ([]json.RawMessage, error) {
	var result []json.RawMessage
	for len(blobs) > 0 {
		n, size := 0, 0
		for n < len(blobs) && n < 256 && len(blobs[n]) <= (4<<20)-size {
			size += len(blobs[n])
			n++
		}
		if n == 0 {
			return nil, v1StageError(TransferErrSizeLimit, "V1 attachment over limit")
		}
		req := struct {
			Op    string   `json:"op"`
			Blobs [][]byte `json:"blobs"`
		}{"parse", blobs[:n]}
		r, err := p.request(ctx, req, nil)
		if err != nil {
			return nil, err
		}
		if len(r.Items) != n {
			return nil, v1StageError(TransferErrPayloadInvalid, "V1 reader response invalid")
		}
		result = append(result, r.Items...)
		blobs = blobs[n:]
	}
	return result, nil
}
