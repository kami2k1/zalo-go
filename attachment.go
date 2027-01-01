package main

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unsafe"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

// The SDK's current multipart API buffers a full request. Bound each upload
// and only read the file on the single outbound worker after confirmation.
const (
	maxUpload          = 8 << 20
	asyncFileThreshold = 2 << 20
	maxDownloadBytes   = 256 << 20
)

var (
	errAttachmentTooLarge    = errors.New("attachment exceeds size limit")
	errAttachmentExpired     = errors.New("attachment expired or unavailable")
	errAttachmentHostBlocked = errors.New("unsupported or blocked media host")
	errAttachmentChecksum    = errors.New("attachment checksum mismatch")
)

type attachment struct {
	capturePNG     []byte
	path           string
	info           os.FileInfo
	photo          bool
	video          bool
	originalHD     bool
	chunkedPhoto   bool
	asyncUpload    bool
	photoURL       string
	quickPhotoURL  string
	thumbURL       string
	thumbContent   []byte
	thumbFileName  string
	sharedFileID   string
	sharedFileURL  string
	sharedFileName string
	sharedFileSize int64
	width          int
	height         int
	preUploaded    *model.UploadedPhoto
	caption        string
	checksum       string
	mimeType       string
}

func formatAttachmentSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", (n+1023)/1024)
	default:
		return fmt.Sprintf("%d B", max(0, n))
	}
}

func inspectAttachment(path string, photo bool) (*attachment, error) {
	return inspectAttachmentLimit(path, photo, maxUpload)
}

func inspectAttachmentLimit(path string, photo bool, limit int64) (*attachment, error) {
	base := filepath.Base(path)
	if !filepath.IsAbs(path) || strings.ContainsAny(base, "\r\n\x00") || strings.IndexFunc(base, unicode.IsControl) >= 0 {
		return nil, errors.New("invalid file name")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return nil, errors.New("invalid file size or type")
	}
	mtype := mime.TypeByExtension(strings.ToLower(filepath.Ext(base)))
	return &attachment{
		path:     path,
		info:     info,
		photo:    photo,
		mimeType: mtype,
	}, nil
}

func (f *attachment) read() ([]byte, error) {
	if f == nil || f.info == nil {
		return nil, errors.New("missing attachment metadata")
	}
	file, err := os.Open(f.path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	same := func() bool {
		st, e := file.Stat()
		return e == nil && st.Mode().IsRegular() && os.SameFile(st, f.info) && st.Size() == f.info.Size() && st.ModTime().Equal(f.info.ModTime())
	}
	if !same() {
		return nil, errors.New("file changed since selection")
	}
	buf := make([]byte, int(f.info.Size()))
	if _, err = io.ReadFull(file, buf); err != nil {
		return nil, err
	}
	if !same() {
		return nil, errors.New("file changed during read")
	}
	f.checksum = zalo.FileMD5Checksum(buf)
	if f.mimeType == "" {
		f.mimeType = http.DetectContentType(buf)
	}
	return buf, nil
}

func offerFile(path string, photo bool) {
	if crop != nil || photoOpen() || groups == nil || groups.picking() || online == nil || sheet != nil || social != nil || selected < 0 || selected >= len(groups.rows) || modalTitle != "" {
		return
	}
	a, err := inspectAttachment(path, photo)
	if err != nil {
		notice("Chọn tệp thông thường có dung lượng từ 1 byte đến 8 MiB")
		return
	}
	r := groups.rows[selected]
	label := "Gửi tệp"
	if photo {
		label = "Gửi ảnh"
	}
	op := operation{action: "upload", id: r.ID, direct: r.Direct, file: a, text: "[Tệp] " + a.info.Name()}
	if photo {
		op.text = "[Hình ảnh]"
	}
	targetName := r.Name
	if selected < len(people) && people[selected].name != "" {
		targetName = people[selected].name
	}
	confirm(label, fmt.Sprintf("%s “%s” (%s) tới %s?", label, a.info.Name(), formatAttachmentSize(a.info.Size()), targetName), func() {
		if online.submit(op) {
			notice("Đang gửi…")
		}
	})
}

func releaseDropText(ev *[64]byte) {
	if p := *(**byte)(unsafe.Pointer(&ev[8])); p != nil {
		api.Free(p)
	}
}

func dropFile(ev *[64]byte) {
	p := *(**byte)(unsafe.Pointer(&ev[8]))
	if p == nil {
		return
	}
	defer api.Free(p)
	if online == nil {
		return
	}
	var path []byte
	for i := 0; i < 32768; i++ {
		b := *(*byte)(unsafe.Add(unsafe.Pointer(p), i))
		if b == 0 {
			break
		}
		path = append(path, b)
	}
	if collectingFiles {
		if len(droppedFiles) <= maxAttachments {
			droppedFiles = append(droppedFiles, string(path))
		}
		return
	}
	if sheet != nil {
		if d, ok := sheet.panel.(*forwardDialog); ok && d.broadcast != nil {
			d.stageBroadcastDrop([]string{string(path)})
		}
		return
	}
	prepareFiles([]string{string(path)}, true)
}

// buildMediaUploadURLPayload builds the exact Zalo PC WebSocket cmd 800 payload
// for FileService.GetMediaUploadURL (CORE-0268): destType 3 = DM, 5 = Group.
func buildMediaUploadURLPayload(targetID model.ID, isGroup bool, cliFileID, fileName string, fileSize int64, width, height int) map[string]any {
	destType := 3
	if isGroup {
		destType = 5
	}
	if cliFileID == "" {
		cliFileID = fmt.Sprintf("f-%d", fileSize)
	}
	item := map[string]any{
		"cliFileId": cliFileID,
		"fileName":  fileName,
		"fileSize":  fileSize,
	}
	if width > 0 {
		item["width"] = width
	}
	if height > 0 {
		item["height"] = height
	}
	return map[string]any{
		"clientType":    30,
		"clientVersion": 694,
		"httpVer":       1,
		"destId":        targetID.StripGroupPrefix(),
		"destType":      destType,
		"payload":       []map[string]any{item},
	}
}

// requestMediaUploadURL queries the active WebSocket (cmd 800) for media upload
// endpoints (CORE-0268 FileService.GetMediaUploadURL). Callers treat socket
// unavailability cleanly as a fallback to HTTP chunk upload endpoints.
func requestMediaUploadURL(ctx context.Context, c *zalo.Client, targetID model.ID, isGroup bool, cliFileID, fileName string, fileSize int64, width, height int) ([]string, error) {
	if c == nil || c.File == nil {
		return nil, errors.New("file service unavailable")
	}
	payload := buildMediaUploadURLPayload(targetID, isGroup, cliFileID, fileName, fileSize, width, height)
	raw, err := c.File.GetMediaUploadURL(ctx, payload)
	if err != nil {
		return nil, err
	}
	var reply struct {
		URLs []struct {
			CliFileID string   `json:"cliFileId"`
			ListURLs  []string `json:"listUrls"`
		} `json:"urls"`
	}
	if json.Unmarshal(decodeObject(raw), &reply) != nil {
		return nil, errors.New("invalid upload url response")
	}
	var out []string
	for _, entry := range reply.URLs {
		for _, u := range entry.ListURLs {
			if mediaURL(u) {
				out = append(out, u)
			}
		}
	}
	return out, nil
}

func extractUploadFields(raw json.RawMessage) (fileID, fileURL string) {
	data := decodeObject(raw)
	var m map[string]json.RawMessage
	if json.Unmarshal(data, &m) != nil {
		return "", ""
	}
	pick := func(keys ...string) string {
		for _, k := range keys {
			v := bytes.TrimSpace(m[k])
			if len(v) == 0 || bytes.Equal(v, []byte("null")) {
				continue
			}
			var s string
			if v[0] == '"' {
				if json.Unmarshal(v, &s) == nil && s != "" {
					return s
				}
				continue
			}
			if (v[0] >= '0' && v[0] <= '9') || v[0] == '-' {
				return string(v)
			}
		}
		return ""
	}
	return pick("fileId", "file_id", "id"), pick("fileUrl", "file_url", "url", "normalUrl", "hdUrl", "href")
}

func sendAttachment(ctx context.Context, c *zalo.Client, op *operation) (model.ID, error) {
	if op != nil && op.file != nil && len(op.file.capturePNG) > 0 {
		defer clear(op.file.capturePNG)
	}
	if c == nil || c.File == nil {
		return "", errors.New("file service unavailable")
	}
	if op == nil || op.file == nil || op.id.IsEmpty() {
		return "", errors.New("missing attachment or recipient")
	}
	id := op.id
	if op.direct {
		id = model.ID(strings.TrimPrefix(id.String(), "u"))
	}
	if op.file.quickPhotoURL != "" {
		return sendQuickPhoto(ctx, c, op, id)
	}
	if f := op.file; len(f.capturePNG) > 0 {
		if !f.photo || len(f.capturePNG) > maxUpload || f.width <= 0 || f.height <= 0 {
			return "", errors.New("invalid screenshot")
		}
		res, err := c.File.SendPhotoDirect(ctx, zalo.SendPhotoReq{
			TargetID: id, IsGroup: !op.direct, Content: f.capturePNG, Caption: f.caption, Width: f.width, Height: f.height, FileName: "screenshot.png", ClientID: op.clientID,
		})
		if err != nil {
			return "", err
		}
		if res == nil || res.MsgID.IsEmpty() {
			return "", errors.New("missing screenshot receipt")
		}
		op.clientID = res.ClientID
		return res.MsgID, nil
	}

	// Route 1: Re-send/share existing validated photo URL (CORE-0280).
	if op.file.photo && op.file.photoURL != "" {
		if !mediaURL(op.file.photoURL) {
			return "", errAttachmentHostBlocked
		}
		thumb := op.file.thumbURL
		if thumb != "" && !mediaURL(thumb) {
			thumb = ""
		}
		res, err := c.File.SendPhotoURL(ctx, zalo.SendPhotoURLReq{
			TargetID: id,
			IsGroup:  !op.direct,
			URL:      op.file.photoURL,
			ThumbURL: thumb,
			Width:    op.file.width,
			Height:   op.file.height,
			Caption:  op.file.caption,
			ClientID: op.clientID,
		})
		if err != nil {
			return "", err
		}
		if res == nil {
			return "", errors.New("missing upload response")
		}
		op.clientID = res.ClientID
		return res.MsgID, nil
	}

	// Route 2: Send already-uploaded original photo metadata (CORE-0279).
	if op.file.photo && op.file.preUploaded != nil {
		up := op.file.preUploaded
		res, err := c.File.SendPhotoOriginal(ctx, zalo.SendPhotoReq{
			TargetID:  id,
			IsGroup:   !op.direct,
			PhotoID:   up.PhotoID,
			ClientID:  op.clientID,
			NormalURL: up.NormalURL,
			HDURL:     up.HDURL,
			ThumbURL:  up.ThumbURL,
			OriURL:    up.OriURL,
			Width:     op.file.width,
			Height:    op.file.height,
			Caption:   op.file.caption,
		})
		if err != nil {
			return "", err
		}
		if res == nil {
			return "", errors.New("missing upload response")
		}
		op.clientID = res.ClientID
		return res.MsgID, nil
	}

	// Route 2b: Share already-uploaded file by URL (CORE-0283 FileService.ShareFile).
	if !op.file.photo && !op.file.video && op.file.sharedFileURL != "" {
		if !mediaURL(op.file.sharedFileURL) {
			return "", errAttachmentHostBlocked
		}
		fileName := op.file.sharedFileName
		if fileName == "" && op.file.info != nil {
			fileName = op.file.info.Name()
		}
		if fileName == "" {
			fileName = "file.bin"
		}
		res, err := c.File.ShareFile(ctx, zalo.SendFileReq{
			TargetID: id,
			IsGroup:  !op.direct,
			FileID:   op.file.sharedFileID,
			FileURL:  op.file.sharedFileURL,
			FileName: fileName,
			FileSize: op.file.sharedFileSize,
			Checksum: op.file.checksum,
			Ext:      strings.TrimPrefix(strings.ToLower(filepath.Ext(fileName)), "."),
			ClientID: op.clientID,
		})
		if err != nil {
			return "", err
		}
		if res == nil {
			return "", errors.New("missing upload response")
		}
		op.clientID = res.ClientID
		return res.MsgID, nil
	}

	data, err := op.file.read()
	if err != nil {
		return "", err
	}
	defer clear(data)
	checksum := op.file.checksum
	if checksum == "" {
		checksum = zalo.FileMD5Checksum(data)
		op.file.checksum = checksum
	}

	var res *model.SendResult
	switch {
	case op.file.video:
		// CORE-0281 + CORE-0290: Video upload + poster thumbnail upload & send.
		movie := inspectMovie(data)
		if movie.width == 0 || movie.height == 0 || movie.duration <= 0 {
			return "", errors.New("invalid mp4")
		}
		thumbBytes := op.file.thumbContent
		thumbName := op.file.thumbFileName
		if len(thumbBytes) == 0 && op.file.path != "" {
			thumbBytes = extractVideoPoster(ctx, op.file.path)
		}
		if len(thumbBytes) > 0 && thumbName == "" {
			thumbName = "thumb.jpg"
		}
		res, err = c.File.SendVideo(ctx, zalo.SendVideoReq{
			TargetID:      id,
			IsGroup:       !op.direct,
			FileName:      op.file.info.Name(),
			Content:       data,
			FileSize:      int64(len(data)),
			Width:         movie.width,
			Height:        movie.height,
			Duration:      movie.duration,
			Title:         op.file.caption,
			ClientID:      op.clientID,
			ThumbFileName: thumbName,
			ThumbContent:  thumbBytes,
		})
	case op.file.photo:
		cfg, _, e := image.DecodeConfig(bytes.NewReader(data))
		if e != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 16384 || cfg.Height > 16384 {
			return "", errors.New("invalid image")
		}
		req := zalo.SendPhotoReq{
			TargetID: id,
			IsGroup:  !op.direct,
			FileName: op.file.info.Name(),
			Content:  data,
			FileSize: int64(len(data)),
			HDSize:   int64(len(data)),
			Caption:  op.file.caption,
			Width:    cfg.Width,
			Height:   cfg.Height,
			ClientID: op.clientID,
		}
		if op.file.originalHD {
			// CORE-0286 + CORE-0279: True HD original photo upload (/photo_original/upload -> /photo_original/send).
			up, upErr := c.File.UploadPhotoOriginal(ctx, zalo.UploadChunkReq{
				TargetID:  id,
				IsGroup:   !op.direct,
				FileName:  op.file.info.Name(),
				Content:   data,
				TotalSize: int64(len(data)),
				ClientID:  op.clientID,
			})
			if upErr != nil {
				return "", upErr
			}
			if up == nil || (up.NormalURL == "" && up.HDURL == "" && up.OriURL == "") {
				return "", zalo.ErrUploadPending
			}
			req.PhotoID = up.PhotoID
			req.NormalURL = up.NormalURL
			req.HDURL = up.HDURL
			req.ThumbURL = up.ThumbURL
			req.OriURL = up.OriURL
			res, err = c.File.SendPhotoOriginal(ctx, req)
		} else if op.file.chunkedPhoto {
			// CORE-0277: 2-step UploadPhoto + SendPhotoOriginal.
			res, err = c.File.SendPhoto(ctx, req)
		} else {
			// CORE-0278: Single-shot direct photo send.
			res, err = c.File.SendPhotoDirect(ctx, req)
		}
	case op.file.asyncUpload || len(data) > asyncFileThreshold:
		// CORE-0268: Best-effort WS cmd 800 upload URL query; falls back cleanly
		// to HTTP chunked upload when the socket is disconnected or returns empty.
		_, _ = requestMediaUploadURL(ctx, c, id, !op.direct, op.clientID, op.file.info.Name(), int64(len(data)), 0, 0)
		// CORE-0267 + CORE-0275: Chunked async upload + MD5 checksum + SendAsyncFile.
		upRaw, upErr := c.File.UploadAsyncChunk(ctx, zalo.UploadChunkReq{
			TargetID:  id,
			IsGroup:   !op.direct,
			FileName:  op.file.info.Name(),
			Content:   data,
			TotalSize: int64(len(data)),
			ClientID:  op.clientID,
		})
		if upErr != nil {
			return "", upErr
		}
		fileID, fileURL := extractUploadFields(upRaw)
		if fileURL == "" {
			return "", errors.New("missing uploaded file url")
		}
		res, err = c.File.SendAsyncFile(ctx, zalo.SendFileReq{
			TargetID: id,
			IsGroup:  !op.direct,
			FileID:   fileID,
			FileURL:  fileURL,
			FileName: op.file.info.Name(),
			FileSize: int64(len(data)),
			Checksum: checksum,
			Ext:      strings.TrimPrefix(strings.ToLower(filepath.Ext(op.file.info.Name())), "."),
			ClientID: op.clientID,
		})
	default:
		// CORE-0276: Standard file upload.
		res, err = c.File.SendFile(ctx, zalo.SendFileReq{
			TargetID: id,
			IsGroup:  !op.direct,
			FileName: op.file.info.Name(),
			FileSize: int64(len(data)),
			Checksum: checksum,
			Content:  data,
			ClientID: op.clientID,
		})
	}
	if err != nil {
		return "", err
	}
	if res == nil {
		return "", errors.New("missing upload response")
	}
	op.clientID = res.ClientID
	return res.MsgID, nil
}

func extractVideoPoster(ctx context.Context, videoPath string) []byte {
	exe, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil
	}
	subCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(subCtx, exe, "-hide_banner", "-loglevel", "error", "-i", videoPath, "-frames:v", "1", "-f", "image2pipe", "-vcodec", "mjpeg", "pipe:1")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil || out.Len() == 0 || out.Len() > 2<<20 {
		return nil
	}
	return out.Bytes()
}

func safeDownloadDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Downloads", "ZaloGo"), nil
}

// openSafeMediaStream fetches a media/file URL with strict host allowlisting,
// zero cookies, safe redirect inspection (max 3 hops, every hop validated),
// and upfront size limit enforcement.
func openSafeMediaStream(ctx context.Context, c *http.Client, link string, limit int64) (io.ReadCloser, int, error) {
	body, status, _, err := openSafeMediaStreamInfo(ctx, c, link, limit)
	return body, status, err
}

func openSafeMediaStreamInfo(ctx context.Context, c *http.Client, link string, limit int64) (io.ReadCloser, int, int64, error) {
	if !mediaURL(link) {
		return nil, 0, -1, errAttachmentHostBlocked
	}
	if c == nil {
		c = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, 0, -1, err
	}
	client := *c
	client.Jar = nil
	redirectBlocked := false
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 || !mediaURL(r.URL.String()) {
			redirectBlocked = true
			return http.ErrUseLastResponse
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, -1, err
	}
	if redirectBlocked {
		resp.Body.Close()
		return nil, resp.StatusCode, -1, errAttachmentHostBlocked
	}
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		resp.Body.Close()
		return nil, resp.StatusCode, -1, errAttachmentExpired
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, resp.StatusCode, -1, fmt.Errorf("attachment http status %d", resp.StatusCode)
	}
	if limit > 0 && resp.ContentLength > limit {
		resp.Body.Close()
		return nil, resp.StatusCode, resp.ContentLength, errAttachmentTooLarge
	}
	return resp.Body, resp.StatusCode, resp.ContentLength, nil
}

// safeDownloadAttachment streams an attachment up to maxSize (capped at 256 MiB)
// into dir with path containment verification, streaming MD5 checksum check,
// progress callbacks, and atomic cleanup on error or cancellation.
func safeDownloadAttachment(ctx context.Context, c *http.Client, dir, name, link string, maxSize int64, expectedMD5 string, onProgress func(downloaded, total int64)) (string, error) {
	if maxSize <= 0 || maxSize > maxDownloadBytes {
		maxSize = maxDownloadBytes
	}
	body, _, totalLen, err := openSafeMediaStreamInfo(ctx, c, link, maxSize)
	if err != nil {
		return "", err
	}
	defer body.Close()

	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(absDir, 0700); err != nil {
		return "", err
	}
	safeName := downloadName(name)
	f, err := os.CreateTemp(absDir, "Zalo-*-"+safeName)
	if err != nil {
		return "", err
	}
	targetPath := f.Name()
	cleanup := func(cause error) (string, error) {
		_ = f.Close()
		_ = os.Remove(targetPath)
		return "", cause
	}
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return cleanup(err)
	}
	rel, err := filepath.Rel(absDir, absTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return cleanup(errors.New("unsafe download path"))
	}

	if err := writeDownloadStream(ctx, f, body, maxSize, totalLen, expectedMD5, onProgress); err != nil {
		return cleanup(err)
	}
	if err = f.Close(); err != nil {
		_ = os.Remove(targetPath)
		return "", err
	}
	return targetPath, nil
}

func writeDownloadStream(ctx context.Context, f io.Writer, body io.Reader, maxSize, totalLen int64, expectedMD5 string, onProgress func(int64, int64)) error {
	hasher := md5.New()
	limited := io.LimitReader(body, maxSize+1)
	buf := make([]byte, 32<<10)
	var written int64
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, rerr := limited.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxSize {
				return errAttachmentTooLarge
			}
			if nw, werr := f.Write(buf[:n]); werr != nil {
				return werr
			} else if nw != n {
				return io.ErrShortWrite
			}
			_, _ = hasher.Write(buf[:n])
			if onProgress != nil {
				onProgress(written, totalLen)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if written == 0 || totalLen > 0 && totalLen != written {
		return io.ErrUnexpectedEOF
	}
	if expected := strings.TrimSpace(expectedMD5); expected != "" {
		actual := hex.EncodeToString(hasher.Sum(nil))
		if !strings.EqualFold(actual, expected) {
			return errAttachmentChecksum
		}
	}
	return nil
}

var revealFileStartFn = func(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	return cmd.Start()
}

func revealFileCommandForOS(goos, absPath string) (string, []string) {
	switch goos {
	case "windows":
		return "explorer.exe", []string{"/select," + filepath.Clean(absPath)}
	case "darwin":
		return "open", []string{"-R", absPath}
	default:
		return "xdg-open", []string{filepath.Dir(absPath)}
	}
}

// revealInFileManager highlights a downloaded file inside the host OS file
// manager (Windows Explorer /select, macOS Finder -R, Linux xdg-open parent dir).
func revealInFileManager(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("empty file path")
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(absPath); err != nil {
		// If file was moved/deleted, fall back to opening its containing directory if present.
		dir := filepath.Dir(absPath)
		if info, derr := os.Stat(dir); derr == nil && info.IsDir() {
			if runtime.GOOS == "windows" {
				return revealFileStartFn("explorer.exe", filepath.Clean(dir))
			}
			if runtime.GOOS == "darwin" {
				return revealFileStartFn("open", dir)
			}
			return revealFileStartFn("xdg-open", dir)
		}
		return err
	}
	exe, args := revealFileCommandForOS(runtime.GOOS, absPath)
	return revealFileStartFn(exe, args...)
}
