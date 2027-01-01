//go:build windows

package desktop

import (
	"context"
	"errors"
	"runtime"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
)

// All COM objects stay on the same OS thread. The Windows shared-mode audio
// engine converts the default render mix to the call's mono 16 kHz format.
func withLoopbackClient(use func(*wca.IAudioClient, *wca.IAudioCaptureClient) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
		var e *ole.OleError
		if !errors.As(err, &e) || e.Code() != 1 {
			return err
		}
	}
	defer ole.CoUninitialize()
	var devices *wca.IMMDeviceEnumerator
	if err := wca.CoCreateInstance(wca.CLSID_MMDeviceEnumerator, 0, wca.CLSCTX_INPROC_SERVER, wca.IID_IMMDeviceEnumerator, &devices); err != nil {
		return err
	}
	defer devices.Release()
	var dev *wca.IMMDevice
	if err := devices.GetDefaultAudioEndpoint(wca.ERender, wca.EConsole, &dev); err != nil {
		return err
	}
	defer dev.Release()
	var client *wca.IAudioClient
	if err := dev.Activate(wca.IID_IAudioClient, wca.CLSCTX_ALL, nil, &client); err != nil {
		return err
	}
	defer client.Release()
	format := wca.WAVEFORMATEX{WFormatTag: 1, NChannels: 1, NSamplesPerSec: 16000, NAvgBytesPerSec: 32000, NBlockAlign: 2, WBitsPerSample: 16}
	if err := client.Initialize(wca.AUDCLNT_SHAREMODE_SHARED, wca.AUDCLNT_STREAMFLAGS_LOOPBACK|wca.AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM, 1000000, 0, &format, nil); err != nil {
		return err
	}
	var reader *wca.IAudioCaptureClient
	if err := client.GetService(wca.IID_IAudioCaptureClient, &reader); err != nil {
		return err
	}
	defer reader.Release()
	return use(client, reader)
}

func runSystemAudio(ctx context.Context, s *shareAudioStream, ready func()) error {
	return withLoopbackClient(func(client *wca.IAudioClient, reader *wca.IAudioCaptureClient) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := client.Start(); err != nil {
			return err
		}
		defer client.Stop()
		ready()
		tick := time.NewTicker(8 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-tick.C:
			}
			for ctx.Err() == nil {
				var size, frames, flags uint32
				if err := reader.GetNextPacketSize(&size); err != nil {
					return err
				}
				if size == 0 {
					break
				}
				var data *byte
				if err := reader.GetBuffer(&data, &frames, &flags, nil, nil); err != nil {
					return err
				}
				if frames > 0 && frames <= 16000 {
					if data == nil || flags&wca.AUDCLNT_BUFFERFLAGS_SILENT != 0 {
						s.push(make([]byte, frames*2))
					} else {
						s.push(unsafe.Slice(data, int(frames)*2))
					}
				}
				if err := reader.ReleaseBuffer(frames); err != nil {
					return err
				}
			}
		}
	})
}
