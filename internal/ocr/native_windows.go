package ocr

// Windows.Media.Ocr provides word boxes directly from memory. All WinRT
// references live on one worker thread and are released before it returns.
// The ABI follows windows.media.ocr.h, windows.graphics.imaging.h,
// windows.storage.streams.h, robuffer.h and asyncinfo.h in the Windows SDK.
import (
	"context"
	"fmt"
	"image"
	"math"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	ole "github.com/go-ole/go-ole"
	"golang.org/x/sys/windows"
)

func hideWindow(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }

var (
	combase         = windows.NewLazySystemDLL("combase.dll")
	roInitialize    = combase.NewProc("RoInitialize")
	roUninitialize  = combase.NewProc("RoUninitialize")
	ocrStaticsID    = ole.NewGUID("{5BFFA85A-3384-3540-9940-699120D428A8}")
	bitmapStaticsID = ole.NewGUID("{DF0385DB-672F-4A9D-806E-C2442F343E86}")
	bufferFactoryID = ole.NewGUID("{71AF914D-C10F-484B-BC50-14BC623B3A27}")
	byteAccessID    = ole.NewGUID("{905A0FEF-BC53-11DF-8C49-001E4FC686DA}")
	asyncInfoID     = ole.NewGUID("{00000036-0000-0000-C000-000000000046}")
)

type rtObject struct{ vt *[11]uintptr }

func checkHR(hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("Windows OCR error 0x%08x", uint32(hr))
	}
	return nil
}
func resultObject(p *rtObject, hr uintptr) (*rtObject, error) {
	if err := checkHR(hr); err != nil {
		return nil, err
	}
	if p == nil {
		return nil, ErrUnavailable
	}
	return p, nil
}
func factory(name string, iid *ole.GUID) (*rtObject, error) {
	p, err := ole.RoGetActivationFactory(name, iid)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, ErrUnavailable
	}
	return (*rtObject)(unsafe.Pointer(p)), nil
}

func (o *rtObject) release() {
	syscall.SyscallN(o.vt[2], uintptr(unsafe.Pointer(o)))
}

func (o *rtObject) query(iid *ole.GUID) (*rtObject, error) {
	var p *rtObject
	h, _, _ := syscall.SyscallN(o.vt[0], uintptr(unsafe.Pointer(o)), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&p)))
	return resultObject(p, h)
}

func (o *rtObject) get(slot int, out unsafe.Pointer) error {
	h, _, _ := syscall.SyscallN(o.vt[slot], uintptr(unsafe.Pointer(o)), uintptr(out))
	return checkHR(h)
}

func (o *rtObject) object(slot int) (*rtObject, error) {
	var p *rtObject
	if err := o.get(slot, unsafe.Pointer(&p)); err != nil {
		return nil, err
	}
	if p == nil {
		return nil, ErrUnavailable
	}
	return p, nil
}

func (o *rtObject) item(slot int, index uint32) (*rtObject, error) {
	var p *rtObject
	h, _, _ := syscall.SyscallN(o.vt[slot], uintptr(unsafe.Pointer(o)), uintptr(index), uintptr(unsafe.Pointer(&p)))
	return resultObject(p, h)
}

func (o *rtObject) stringAt(slot int) (string, error) {
	var s ole.HString
	if err := o.get(slot, unsafe.Pointer(&s)); err != nil {
		return "", err
	}
	if s == 0 {
		return "", nil
	}
	defer ole.DeleteHString(s)
	return s.String(), nil
}

func withEngine(ctx context.Context, run func(*rtObject) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if roInitialize.Find() != nil || roUninitialize.Find() != nil {
		return ErrUnavailable
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h, _, _ := roInitialize.Call(1) // RO_INIT_MULTITHREADED, S_FALSE is success
	if err := checkHR(h); err != nil {
		return err
	}
	defer roUninitialize.Call()
	factory, err := factory("Windows.Media.Ocr.OcrEngine", ocrStaticsID)
	if err != nil {
		return err
	}
	defer factory.release()
	// Try the user's preferred installed OCR language. Some systems have
	// a recognizer installed for a different language from the UI.
	engine, err := factory.object(10)
	if err != nil {
		languages, e := factory.object(7)
		if e != nil {
			return err
		}
		defer languages.release()
		language, e := languages.item(6, 0)
		if e != nil {
			return err
		}
		defer language.release()
		h, _, _ = syscall.SyscallN(factory.vt[9], uintptr(unsafe.Pointer(factory)), uintptr(unsafe.Pointer(language)), uintptr(unsafe.Pointer(&engine)))
		if _, e = resultObject(engine, h); e != nil {
			return e
		}
	}
	defer engine.release()
	if err := ctx.Err(); err != nil {
		return err
	}
	return run(engine)
}

func nativeAvailable() bool {
	return withEngine(context.Background(), func(*rtObject) error { return nil }) == nil
}

func grayBitmap(im *image.Gray) (*rtObject, error) {
	w, h := im.Rect.Dx(), im.Rect.Dy()
	if w < 1 || h < 1 || w > maxDimension || h > maxDimension || im.Stride != w || len(im.Pix) != w*h {
		return nil, errInvalid
	}
	buffers, err := factory("Windows.Storage.Streams.Buffer", bufferFactoryID)
	if err != nil {
		return nil, err
	}
	defer buffers.release()
	buf, err := buffers.item(6, uint32(w*h)) // IBufferFactory.Create
	if err != nil {
		return nil, err
	}
	defer buf.release()
	hr, _, _ := syscall.SyscallN(buf.vt[8], uintptr(unsafe.Pointer(buf)), uintptr(w*h))
	if err = checkHR(hr); err != nil {
		return nil, err
	}
	memory, err := buf.query(byteAccessID)
	if err != nil {
		return nil, err
	}
	defer memory.release()
	var data *byte
	if err = memory.get(3, unsafe.Pointer(&data)); err != nil {
		return nil, err
	}
	if data == nil {
		return nil, errInvalid
	}
	pixels := unsafe.Slice(data, w*h)
	defer clear(pixels)
	copy(pixels, im.Pix)
	bitmaps, err := factory("Windows.Graphics.Imaging.SoftwareBitmap", bitmapStaticsID)
	if err != nil {
		return nil, err
	}
	defer bitmaps.release()
	// ISoftwareBitmapStatics.CreateCopyFromBuffer, BitmapPixelFormat_Gray8.
	var out *rtObject
	hr, _, _ = syscall.SyscallN(bitmaps.vt[9], uintptr(unsafe.Pointer(bitmaps)), uintptr(unsafe.Pointer(buf)), 62, uintptr(w), uintptr(h), uintptr(unsafe.Pointer(&out)))
	return resultObject(out, hr)
}

func awaitResult(ctx context.Context, operation *rtObject) (*rtObject, error) {
	info, err := operation.query(asyncInfoID)
	if err != nil {
		return nil, err
	}
	defer info.release()
	timer := time.NewTicker(12 * time.Millisecond)
	defer timer.Stop()
	for {
		var status uint32
		if err = info.get(7, unsafe.Pointer(&status)); err != nil {
			return nil, err
		}
		switch status {
		case 1:
			return operation.object(8) // IAsyncOperation<OcrResult>.GetResults
		case 2:
			return nil, context.Canceled
		case 3:
			var code int32
			if err = info.get(8, unsafe.Pointer(&code)); err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("Windows OCR task failed 0x%08x", uint32(code))
		case 0:
		default:
			return nil, errInvalid
		}
		select {
		case <-ctx.Done():
			syscall.SyscallN(info.vt[9], uintptr(unsafe.Pointer(info))) // Cancel
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func nativeWord(w *rtObject, bounds image.Rectangle) (Word, error) {
	var rect struct{ X, Y, W, H float32 }
	if err := w.get(6, unsafe.Pointer(&rect)); err != nil {
		return Word{}, err
	}
	if !(rect.W > 0 && rect.H > 0 && rect.X >= 0 && rect.Y >= 0 && rect.X+rect.W <= maxDimension+1 && rect.Y+rect.H <= maxDimension+1) {
		return Word{}, nil
	}
	box := image.Rect(int(rect.X), int(rect.Y), int(math.Ceil(float64(rect.X+rect.W))), int(math.Ceil(float64(rect.Y+rect.H)))).Intersect(bounds)
	if box.Empty() {
		return Word{}, nil
	}
	text, err := w.stringAt(7)
	return Word{Box: box, Text: strings.TrimSpace(text)}, err
}

func nativeLine(ctx context.Context, line *rtObject, b image.Rectangle, remaining *int, budget *int) ([]Word, error) {
	list, err := line.object(6)
	if err != nil {
		return nil, err
	}
	defer list.release()
	var count uint32
	if err = list.get(7, unsafe.Pointer(&count)); err != nil {
		return nil, err
	}
	if int(count) > *remaining {
		return nil, errInvalid
	}
	*remaining -= int(count)
	out := make([]Word, 0, count)
	for i := uint32(0); i < count; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p, err := list.item(6, i)
		if err != nil {
			return nil, err
		}
		word, err := nativeWord(p, b)
		p.release()
		if err != nil {
			return nil, err
		}
		*budget -= len(word.Text)
		if *budget < 0 {
			return nil, errInvalid
		}
		if word.Text != "" {
			out = append(out, word)
		}
	}
	text, err := line.stringAt(7)
	if err != nil {
		return nil, err
	}
	return spaced(out, strings.TrimSpace(text)), nil
}

func nativeLines(ctx context.Context, result *rtObject, b image.Rectangle) ([][]Word, error) {
	list, err := result.object(6)
	if err != nil {
		return nil, err
	}
	defer list.release()
	var count uint32
	if err = list.get(7, unsafe.Pointer(&count)); err != nil {
		return nil, err
	}
	if count > maxWords {
		return nil, errInvalid
	}
	remaining, budget := maxWords, maxTextBytes
	out := make([][]Word, 0, count)
	for i := uint32(0); i < count; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		line, err := list.item(6, i)
		if err != nil {
			return nil, err
		}
		words, err := nativeLine(ctx, line, b, &remaining, &budget)
		line.release()
		if err != nil {
			return nil, err
		}
		if len(words) > 0 {
			out = append(out, words)
		}
	}
	return out, nil
}

func recognizeNative(ctx context.Context, im *image.Gray) (Scan, error) {
	var scan Scan
	err := withEngine(ctx, func(engine *rtObject) error {
		bitmap, err := grayBitmap(im)
		if err != nil {
			return err
		}
		defer bitmap.release()
		var op *rtObject
		h, _, _ := syscall.SyscallN(engine.vt[6], uintptr(unsafe.Pointer(engine)), uintptr(unsafe.Pointer(bitmap)), uintptr(unsafe.Pointer(&op)))
		if _, err = resultObject(op, h); err != nil {
			return err
		}
		defer op.release()
		result, err := awaitResult(ctx, op)
		if err != nil {
			return err
		}
		defer result.release()
		lines, err := nativeLines(ctx, result, im.Bounds())
		if err != nil {
			return err
		}
		scan = Scan{Width: im.Rect.Dx(), Height: im.Rect.Dy(), Lines: lines}
		return ctx.Err()
	})
	if err != nil {
		return Scan{}, err
	}
	return scan, nil
}
