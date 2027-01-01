//go:build windows

package desktop

import (
	"errors"
	"fmt"
	"image"
	"math"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	dwriteFactoryTypeShared = 0

	dwriteFontFaceTypeTrueType = 1

	dwriteFontSimulationsNone    = 0x0000
	dwriteFontSimulationsBold    = 0x0001
	dwriteFontSimulationsOblique = 0x0002

	dwriteRenderingModeNaturalSymmetric = 5
	dwriteMeasuringModeNatural          = 0
	dwriteGridFitModeDefault            = 0

	dwriteTextAntialiasModeClearType = 0
	dwriteTextAntialiasModeGrayscale = 1

	dwriteTextureAliased1x1   = 0
	dwriteTextureClearType3x1 = 1

	dwriteReadingDirectionLeftToRight = 0

	dwErrNotSufficientBuffer = 0x8007007A
	dwErrNoInterface         = 0x80004002
	dwOK                     = 0

	// CSS body { letter-spacing: .2px } in Real Zalo PC (compact-app-pc.*.css).
	uiLetterSpacingPx = 0.2
)

var (
	modDWrite               = windows.NewLazySystemDLL("dwrite.dll")
	procDWriteCreateFactory = modDWrite.NewProc("DWriteCreateFactory")

	// IID_IDWriteFactory5 = {958DB99A-BE2A-4F09-AF7D-65189803D1D3}
	iidIDWriteFactory5 = windows.GUID{
		Data1: 0x958DB99A,
		Data2: 0xBE2A,
		Data3: 0x4F09,
		Data4: [8]byte{0xAF, 0x7D, 0x65, 0x18, 0x98, 0x03, 0xD1, 0xD3},
	}
	// IID_IUnknown = {00000000-0000-0000-C000-000000000046}
	iidIUnknown = windows.GUID{
		Data1: 0x00000000,
		Data2: 0x0000,
		Data3: 0x0000,
		Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	// IID_IDWriteTextAnalysisSource = {688e1a58-5094-47c8-adc8-fbcea60ae92b}
	iidIDWriteTextAnalysisSource = windows.GUID{
		Data1: 0x688E1A58,
		Data2: 0x5094,
		Data3: 0x47C8,
		Data4: [8]byte{0xAD, 0xC8, 0xFB, 0xCE, 0xA6, 0x0A, 0xE9, 0x2B},
	}
	// IID_IDWriteTextAnalysisSink = {5810cd44-0ca0-4701-b3fa-bec5182ae4f6}
	iidIDWriteTextAnalysisSink = windows.GUID{
		Data1: 0x5810CD44,
		Data2: 0x0CA0,
		Data3: 0x4701,
		Data4: [8]byte{0xB3, 0xFA, 0xBE, 0xC5, 0x18, 0x2A, 0xE4, 0xF6},
	}
)

type dwIUnknownVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
}

type dwIUnknown struct {
	vtbl *dwIUnknownVtbl
}

func dwRelease(obj unsafe.Pointer) {
	if obj == nil {
		return
	}
	u := (*dwIUnknown)(obj)
	if u.vtbl != nil && u.vtbl.Release != 0 {
		_, _, _ = syscall.SyscallN(u.vtbl.Release, uintptr(obj))
	}
}

func dwHRFailed(hr uintptr) bool {
	return int32(hr) < 0
}

type dwFactory5Vtbl struct {
	dwIUnknownVtbl
	// IDWriteFactory (slots 3..23)
	GetSystemFontCollection        uintptr
	CreateCustomFontCollection     uintptr
	RegisterFontCollectionLoader   uintptr
	UnregisterFontCollectionLoader uintptr
	CreateFontFileReference        uintptr
	CreateCustomFontFileReference  uintptr
	CreateFontFace                 uintptr
	CreateRenderingParams          uintptr
	CreateMonitorRenderingParams   uintptr
	CreateCustomRenderingParams    uintptr
	RegisterFontFileLoader         uintptr
	UnregisterFontFileLoader       uintptr
	CreateTextFormat               uintptr
	CreateTypography               uintptr
	GetGdiInterop                  uintptr
	CreateTextLayout               uintptr
	CreateGdiCompatibleTextLayout  uintptr
	CreateEllipsisTrimmingSign     uintptr
	CreateTextAnalyzer             uintptr
	CreateNumberSubstitution       uintptr
	CreateGlyphRunAnalysis         uintptr
	// IDWriteFactory1 (slots 24..25)
	GetEudcFontCollection        uintptr
	CreateCustomRenderingParams1 uintptr
	// IDWriteFactory2 (slots 26..30)
	GetSystemFontFallback        uintptr
	CreateFontFallbackBuilder    uintptr
	TranslateColorGlyphRun       uintptr
	CreateCustomRenderingParams2 uintptr
	CreateGlyphRunAnalysis2      uintptr
	// IDWriteFactory3 (slots 31..39)
	CreateGlyphRunAnalysis3         uintptr
	CreateCustomRenderingParams3    uintptr
	CreateFontFaceReference1        uintptr
	CreateFontFaceReference2        uintptr
	GetSystemFontSet                uintptr
	CreateFontSetBuilder3           uintptr
	CreateFontCollectionFromFontSet uintptr
	GetSystemFontCollection3        uintptr
	GetFontDownloadQueue            uintptr
	// IDWriteFactory4 (slots 40..42)
	TranslateColorGlyphRun4 uintptr
	ComputeGlyphOrigins1    uintptr
	ComputeGlyphOrigins2    uintptr
	// IDWriteFactory5 (slots 43..47)
	CreateFontSetBuilder5        uintptr
	CreateInMemoryFontFileLoader uintptr
	CreateHttpFontFileLoader     uintptr
	AnalyzeContainerType         uintptr
	UnpackFontFile               uintptr
}

type dwFactory5 struct {
	vtbl *dwFactory5Vtbl
}

type dwInMemoryLoaderVtbl struct {
	dwIUnknownVtbl
	CreateStreamFromKey             uintptr
	CreateInMemoryFontFileReference uintptr
	GetFileCount                    uintptr
}

type dwInMemoryLoader struct {
	vtbl *dwInMemoryLoaderVtbl
}

type dwFontFaceVtbl struct {
	dwIUnknownVtbl
	GetType                      uintptr
	GetFiles                     uintptr
	GetIndex                     uintptr
	GetSimulations               uintptr
	IsSymbolFont                 uintptr
	GetMetrics                   uintptr
	GetGlyphCount                uintptr
	GetDesignGlyphMetrics        uintptr
	GetGlyphIndices              uintptr
	TryGetFontTable              uintptr
	ReleaseFontTable             uintptr
	GetGlyphRunOutline           uintptr
	GetRecommendedRenderingMode  uintptr
	GetGdiCompatibleMetrics      uintptr
	GetGdiCompatibleGlyphMetrics uintptr
}

type dwFontFace struct {
	vtbl *dwFontFaceVtbl
}

type dwTextAnalyzerVtbl struct {
	dwIUnknownVtbl
	AnalyzeScript                   uintptr
	AnalyzeBidi                     uintptr
	AnalyzeNumberSubstitution       uintptr
	AnalyzeLineBreakpoints          uintptr
	GetGlyphs                       uintptr
	GetGlyphPlacements              uintptr
	GetGdiCompatibleGlyphPlacements uintptr
}

type dwTextAnalyzer struct {
	vtbl *dwTextAnalyzerVtbl
}

type dwGlyphRunAnalysisVtbl struct {
	dwIUnknownVtbl
	GetAlphaTextureBounds uintptr
	CreateAlphaTexture    uintptr
	GetAlphaBlendParams   uintptr
}

type dwGlyphRunAnalysis struct {
	vtbl *dwGlyphRunAnalysisVtbl
}

type dwriteGlyphOffset struct {
	advanceOffset  float32
	ascenderOffset float32
}

type dwriteGlyphRun struct {
	fontFace      *dwFontFace
	fontEmSize    float32
	glyphCount    uint32
	glyphIndices  *uint16
	glyphAdvances *float32
	glyphOffsets  *dwriteGlyphOffset
	isSideways    int32
	bidiLevel     uint32
}

type dwriteMatrix struct {
	m11, m12, m21, m22, dx, dy float32
}

type dwriteScriptAnalysis struct {
	script uint16
	_      uint16
	shapes uint32
}

type dwRect struct {
	left, top, right, bottom int32
}

// Static COM callbacks used once during initialization to query DirectWrite's
// internal Latin script ID via IDWriteTextAnalyzer::AnalyzeScript.
type dwAnalysisSrcVtbl struct {
	dwIUnknownVtbl
	GetTextAtPosition            uintptr
	GetTextBeforePosition        uintptr
	GetParagraphReadingDirection uintptr
	GetLocaleName                uintptr
	GetNumberSubstitution        uintptr
}

type dwAnalysisSinkVtbl struct {
	dwIUnknownVtbl
	SetScriptAnalysis     uintptr
	SetLineBreakpoints    uintptr
	SetBidiLevel          uintptr
	SetNumberSubstitution uintptr
}

type dwAnalysisSrcObj struct {
	vtbl *dwAnalysisSrcVtbl
}

type dwAnalysisSinkObj struct {
	vtbl *dwAnalysisSinkVtbl
}

var (
	dwScriptProbeOnce sync.Once
	dwScriptProbeMu   sync.Mutex
	dwProbeUTF16      = []uint16{'T', 'i', 'e', 'n', 'g', ' ', 'V', 'i', 'e', 't', 0}
	dwProbeLocale     = []uint16{'v', 'i', '-', 'V', 'N', 0}
	dwProbeScript     dwriteScriptAnalysis
	dwProbeScriptSet  bool

	dwSrcVtbl  dwAnalysisSrcVtbl
	dwSinkVtbl dwAnalysisSinkVtbl
	dwSrcObj   dwAnalysisSrcObj
	dwSinkObj  dwAnalysisSinkObj
)

func initDWScriptProbeCallbacks() {
	dwScriptProbeOnce.Do(func() {
		addRef := syscall.NewCallback(func(this uintptr) uintptr { return 1 })
		release := syscall.NewCallback(func(this uintptr) uintptr { return 1 })
		srcQI := syscall.NewCallback(func(this uintptr, riid *windows.GUID, ppv *uintptr) uintptr {
			if ppv == nil || riid == nil {
				return dwErrNoInterface
			}
			if *riid == iidIUnknown || *riid == iidIDWriteTextAnalysisSource {
				*ppv = this
				return dwOK
			}
			*ppv = 0
			return dwErrNoInterface
		})
		sinkQI := syscall.NewCallback(func(this uintptr, riid *windows.GUID, ppv *uintptr) uintptr {
			if ppv == nil || riid == nil {
				return dwErrNoInterface
			}
			if *riid == iidIUnknown || *riid == iidIDWriteTextAnalysisSink {
				*ppv = this
				return dwOK
			}
			*ppv = 0
			return dwErrNoInterface
		})
		getTextAt := syscall.NewCallback(func(this uintptr, pos uint32, outStr *uintptr, outLen *uint32) uintptr {
			n := uint32(len(dwProbeUTF16) - 1)
			if pos >= n {
				*outStr = 0
				*outLen = 0
				return dwOK
			}
			*outStr = uintptr(unsafe.Pointer(&dwProbeUTF16[pos]))
			*outLen = n - pos
			return dwOK
		})
		getTextBefore := syscall.NewCallback(func(this uintptr, pos uint32, outStr *uintptr, outLen *uint32) uintptr {
			n := uint32(len(dwProbeUTF16) - 1)
			if pos == 0 {
				*outStr = 0
				*outLen = 0
				return dwOK
			}
			if pos > n {
				pos = n
			}
			*outStr = uintptr(unsafe.Pointer(&dwProbeUTF16[0]))
			*outLen = pos
			return dwOK
		})
		getDir := syscall.NewCallback(func(this uintptr) uintptr {
			return dwriteReadingDirectionLeftToRight
		})
		getLocale := syscall.NewCallback(func(this uintptr, pos uint32, outLen *uint32, outLocale *uintptr) uintptr {
			n := uint32(len(dwProbeUTF16) - 1)
			rem := uint32(0)
			if pos < n {
				rem = n - pos
			}
			*outLen = rem
			*outLocale = uintptr(unsafe.Pointer(&dwProbeLocale[0]))
			return dwOK
		})
		getNumSub := syscall.NewCallback(func(this uintptr, pos uint32, outLen *uint32, outSub *uintptr) uintptr {
			n := uint32(len(dwProbeUTF16) - 1)
			rem := uint32(0)
			if pos < n {
				rem = n - pos
			}
			*outLen = rem
			*outSub = 0
			return dwOK
		})
		setScript := syscall.NewCallback(func(this uintptr, pos, length uint32, analysis *dwriteScriptAnalysis) uintptr {
			if analysis != nil && !dwProbeScriptSet {
				dwProbeScript = *analysis
				dwProbeScriptSet = true
			}
			return dwOK
		})
		noop4 := syscall.NewCallback(func(this, a, b, c uintptr) uintptr { return dwOK })

		dwSrcVtbl = dwAnalysisSrcVtbl{
			dwIUnknownVtbl:               dwIUnknownVtbl{QueryInterface: srcQI, AddRef: addRef, Release: release},
			GetTextAtPosition:            getTextAt,
			GetTextBeforePosition:        getTextBefore,
			GetParagraphReadingDirection: getDir,
			GetLocaleName:                getLocale,
			GetNumberSubstitution:        getNumSub,
		}
		dwSinkVtbl = dwAnalysisSinkVtbl{
			dwIUnknownVtbl:        dwIUnknownVtbl{QueryInterface: sinkQI, AddRef: addRef, Release: release},
			SetScriptAnalysis:     setScript,
			SetLineBreakpoints:    noop4,
			SetBidiLevel:          noop4,
			SetNumberSubstitution: noop4,
		}
		dwSrcObj.vtbl = &dwSrcVtbl
		dwSinkObj.vtbl = &dwSinkVtbl
	})
}

type dwFaceKey struct {
	slot      int
	italic    bool
	synthBold bool
}

// dwEngine encapsulates DirectWrite COM interfaces, embedded in-memory
// Zalo-Segoe-UI-*.ttf faces, gamma blend LUTs, and reusable scratch buffers.
type dwEngine struct {
	mu               sync.Mutex
	factory          *dwFactory5
	loader           *dwInMemoryLoader
	loaderRegistered bool
	analyzer         *dwTextAnalyzer
	renderParams     *dwIUnknown

	fontFiles map[int]*dwIUnknown
	faces     map[dwFaceKey]*dwFontFace

	latnScript         dwriteScriptAnalysis
	localeUTF16        []uint16
	grayLUTDarkOnLight [766]uint8
	grayLUTLightOnDark [766]uint8

	// Reusable shaping & alpha buffers (kept bounded to avoid Go GC churn).
	u16Buf     []uint16
	clusterMap []uint16
	textProps  []uint16
	glyphIdx   []uint16
	glyphProps []uint16
	advances   []float32
	offsets    []dwriteGlyphOffset
	alphaBuf   []byte
	closed     bool
}

var (
	dwSingletonOnce sync.Once
	dwSingleton     *dwEngine
)

func getDirectWrite() *dwEngine {
	dwSingletonOnce.Do(func() {
		eng, err := newDirectWriteEngine()
		if err == nil {
			dwSingleton = eng
		}
	})
	return dwSingleton
}

func nativeTextAvailable() bool {
	return getDirectWrite() != nil
}

// newDirectWriteEngine initializes a fresh DirectWrite IDWriteFactory5 instance
// with an in-memory font file loader for embedded Zalo-Segoe-UI-*.ttf assets.
// Returns an error (never panics) if dwrite.dll or IDWriteFactory5 is absent.
func newDirectWriteEngine() (*dwEngine, error) {
	if err := modDWrite.Load(); err != nil {
		return nil, fmt.Errorf("load dwrite.dll: %w", err)
	}
	if err := procDWriteCreateFactory.Find(); err != nil {
		return nil, fmt.Errorf("find DWriteCreateFactory: %w", err)
	}

	var factory *dwFactory5
	hr, _, _ := procDWriteCreateFactory.Call(
		uintptr(dwriteFactoryTypeShared),
		uintptr(unsafe.Pointer(&iidIDWriteFactory5)),
		uintptr(unsafe.Pointer(&factory)),
	)
	if dwHRFailed(hr) || factory == nil {
		return nil, fmt.Errorf("DWriteCreateFactory(IDWriteFactory5) failed: 0x%08x", uint32(hr))
	}

	eng := &dwEngine{
		factory:     factory,
		fontFiles:   make(map[int]*dwIUnknown, 8),
		faces:       make(map[dwFaceKey]*dwFontFace, 12),
		localeUTF16: []uint16{'v', 'i', '-', 'V', 'N', 0},
	}
	eng.buildGrayLUTs()

	var loader *dwInMemoryLoader
	hr, _, _ = syscall.SyscallN(
		factory.vtbl.CreateInMemoryFontFileLoader,
		uintptr(unsafe.Pointer(factory)),
		uintptr(unsafe.Pointer(&loader)),
	)
	if dwHRFailed(hr) || loader == nil {
		eng.Close()
		return nil, fmt.Errorf("CreateInMemoryFontFileLoader failed: 0x%08x", uint32(hr))
	}
	eng.loader = loader

	hr, _, _ = syscall.SyscallN(
		factory.vtbl.RegisterFontFileLoader,
		uintptr(unsafe.Pointer(factory)),
		uintptr(unsafe.Pointer(loader)),
	)
	if dwHRFailed(hr) {
		eng.Close()
		return nil, fmt.Errorf("RegisterFontFileLoader failed: 0x%08x", uint32(hr))
	}
	eng.loaderRegistered = true

	var analyzer *dwTextAnalyzer
	hr, _, _ = syscall.SyscallN(
		factory.vtbl.CreateTextAnalyzer,
		uintptr(unsafe.Pointer(factory)),
		uintptr(unsafe.Pointer(&analyzer)),
	)
	if dwHRFailed(hr) || analyzer == nil {
		eng.Close()
		return nil, fmt.Errorf("CreateTextAnalyzer failed: 0x%08x", uint32(hr))
	}
	eng.analyzer = analyzer

	var rp *dwIUnknown
	hr, _, _ = syscall.SyscallN(
		factory.vtbl.CreateRenderingParams,
		uintptr(unsafe.Pointer(factory)),
		uintptr(unsafe.Pointer(&rp)),
	)
	if !dwHRFailed(hr) && rp != nil {
		eng.renderParams = rp
	}

	eng.probeLatinScript()

	// Verify primary Regular Display font loads cleanly from embed.FS.
	if _, err := eng.ensureFaceLocked(0, false, false); err != nil {
		eng.Close()
		return nil, err
	}
	return eng, nil
}

func (e *dwEngine) probeLatinScript() {
	initDWScriptProbeCallbacks()
	dwScriptProbeMu.Lock()
	defer dwScriptProbeMu.Unlock()
	dwProbeScript = dwriteScriptAnalysis{}
	dwProbeScriptSet = false
	hr, _, _ := syscall.SyscallN(
		e.analyzer.vtbl.AnalyzeScript,
		uintptr(unsafe.Pointer(e.analyzer)),
		uintptr(unsafe.Pointer(&dwSrcObj)),
		0,
		uintptr(len(dwProbeUTF16)-1),
		uintptr(unsafe.Pointer(&dwSinkObj)),
	)
	if !dwHRFailed(hr) && dwProbeScriptSet {
		e.latnScript = dwProbeScript
	}
}

func (e *dwEngine) buildGrayLUTs() {
	for sum := 0; sum <= 765; sum++ {
		cov := float64(sum) * (1.0 / 765.0)
		e.grayLUTDarkOnLight[sum] = calibratedTextAlpha(cov, false)
		e.grayLUTLightOnDark[sum] = calibratedTextAlpha(cov, true)
	}
	e.grayLUTDarkOnLight[0], e.grayLUTDarkOnLight[765] = 0, 255
	e.grayLUTLightOnDark[0], e.grayLUTLightOnDark[765] = 0, 255
}

// Close releases all DirectWrite COM objects cleanly in reverse ownership order.
func (e *dwEngine) Close() {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.closed = true

	for k, f := range e.faces {
		dwRelease(unsafe.Pointer(f))
		delete(e.faces, k)
	}
	for k, ff := range e.fontFiles {
		dwRelease(unsafe.Pointer(ff))
		delete(e.fontFiles, k)
	}
	if e.renderParams != nil {
		dwRelease(unsafe.Pointer(e.renderParams))
		e.renderParams = nil
	}
	if e.analyzer != nil {
		dwRelease(unsafe.Pointer(e.analyzer))
		e.analyzer = nil
	}
	if e.loaderRegistered && e.factory != nil && e.loader != nil {
		_, _, _ = syscall.SyscallN(
			e.factory.vtbl.UnregisterFontFileLoader,
			uintptr(unsafe.Pointer(e.factory)),
			uintptr(unsafe.Pointer(e.loader)),
		)
		e.loaderRegistered = false
	}
	if e.loader != nil {
		dwRelease(unsafe.Pointer(e.loader))
		e.loader = nil
	}
	if e.factory != nil {
		dwRelease(unsafe.Pointer(e.factory))
		e.factory = nil
	}
	e.u16Buf = nil
	e.clusterMap = nil
	e.textProps = nil
	e.glyphIdx = nil
	e.glyphProps = nil
	e.advances = nil
	e.offsets = nil
	e.alphaBuf = nil
}

func (e *dwEngine) ensureFontFileLocked(slot int) (*dwIUnknown, error) {
	if slot < 0 || slot >= len(fontFiles) || slot == 2 {
		return nil, errors.New("unsupported DirectWrite font slot")
	}
	if ff := e.fontFiles[slot]; ff != nil {
		return ff, nil
	}
	data, err := files.ReadFile("assets/" + fontFiles[slot])
	if err != nil {
		// Mirror paint.go fallback for optional weights.
		switch slot {
		case 5:
			return e.ensureFontFileLocked(1)
		case 6, 7:
			return e.ensureFontFileLocked(0)
		default:
			return nil, err
		}
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("empty font %s", fontFiles[slot])
	}
	var ff *dwIUnknown
	// ownerObject == nil tells DirectWrite to copy the font bytes internally,
	// keeping font data outside the Go GC heap.
	hr, _, _ := syscall.SyscallN(
		e.loader.vtbl.CreateInMemoryFontFileReference,
		uintptr(unsafe.Pointer(e.loader)),
		uintptr(unsafe.Pointer(e.factory)),
		uintptr(unsafe.Pointer(&data[0])),
		uintptr(uint32(len(data))),
		0,
		uintptr(unsafe.Pointer(&ff)),
	)
	if dwHRFailed(hr) || ff == nil {
		return nil, fmt.Errorf("CreateInMemoryFontFileReference(%s) failed: 0x%08x", fontFiles[slot], uint32(hr))
	}
	e.fontFiles[slot] = ff
	return ff, nil
}

func (e *dwEngine) ensureFaceLocked(slot int, italic, synthBold bool) (*dwFontFace, error) {
	fk := dwFaceKey{slot: slot, italic: italic, synthBold: synthBold}
	if f := e.faces[fk]; f != nil {
		return f, nil
	}
	ff, err := e.ensureFontFileLocked(slot)
	if err != nil {
		return nil, err
	}
	sims := uint32(dwriteFontSimulationsNone)
	if italic {
		sims |= dwriteFontSimulationsOblique
	}
	if synthBold {
		sims |= dwriteFontSimulationsBold
	}
	fileArr := [1]*dwIUnknown{ff}
	var face *dwFontFace
	hr, _, _ := syscall.SyscallN(
		e.factory.vtbl.CreateFontFace,
		uintptr(unsafe.Pointer(e.factory)),
		uintptr(dwriteFontFaceTypeTrueType),
		1,
		uintptr(unsafe.Pointer(&fileArr[0])),
		0,
		uintptr(sims),
		uintptr(unsafe.Pointer(&face)),
	)
	if dwHRFailed(hr) || face == nil {
		return nil, fmt.Errorf("CreateFontFace(slot=%d, sims=%d) failed: 0x%08x", slot, sims, uint32(hr))
	}
	e.faces[fk] = face
	return face, nil
}

// shapeLocked runs IDWriteTextAnalyzer::GetGlyphs + GetGlyphPlacements for s
// at logical emSize = float32(sz) and applies global +0.2px CSS letter-spacing.
// Returns (glyphCount, totalAdvance, ok). ok is false if any glyph is missing
// (index 0) so the caller falls back cleanly to system-font fallbackFace.
func (e *dwEngine) shapeLocked(s string, face *dwFontFace, sz int) (int, float64, bool) {
	if s == "" || face == nil || sz <= 0 {
		return 0, 0, false
	}
	e.u16Buf = e.u16Buf[:0]
	for _, r := range s {
		e.u16Buf = utf16.AppendRune(e.u16Buf, r)
	}
	textLen := len(e.u16Buf)
	if textLen == 0 {
		return 0, 0, false
	}

	if cap(e.clusterMap) < textLen {
		e.clusterMap = make([]uint16, textLen)
		e.textProps = make([]uint16, textLen)
	}
	e.clusterMap = e.clusterMap[:textLen]
	e.textProps = e.textProps[:textLen]

	maxGlyphs := 3*textLen/2 + 16
	var actualGlyphs uint32
	for attempt := 0; attempt < 4; attempt++ {
		if cap(e.glyphIdx) < maxGlyphs {
			e.glyphIdx = make([]uint16, maxGlyphs)
			e.glyphProps = make([]uint16, maxGlyphs)
		}
		e.glyphIdx = e.glyphIdx[:maxGlyphs]
		e.glyphProps = e.glyphProps[:maxGlyphs]

		hr, _, _ := syscall.SyscallN(
			e.analyzer.vtbl.GetGlyphs,
			uintptr(unsafe.Pointer(e.analyzer)),
			uintptr(unsafe.Pointer(&e.u16Buf[0])),
			uintptr(uint32(textLen)),
			uintptr(unsafe.Pointer(face)),
			0, // isSideways
			0, // isRightToLeft
			uintptr(unsafe.Pointer(&e.latnScript)),
			uintptr(unsafe.Pointer(&e.localeUTF16[0])),
			0, // numberSubstitution
			0, // features
			0, // featureRangeLengths
			0, // featureRanges
			uintptr(uint32(maxGlyphs)),
			uintptr(unsafe.Pointer(&e.clusterMap[0])),
			uintptr(unsafe.Pointer(&e.textProps[0])),
			uintptr(unsafe.Pointer(&e.glyphIdx[0])),
			uintptr(unsafe.Pointer(&e.glyphProps[0])),
			uintptr(unsafe.Pointer(&actualGlyphs)),
		)
		if uint32(hr) == dwErrNotSufficientBuffer {
			maxGlyphs *= 2
			continue
		}
		if dwHRFailed(hr) {
			return 0, 0, false
		}
		break
	}

	gc := int(actualGlyphs)
	if gc <= 0 || gc > len(e.glyphIdx) {
		return 0, 0, false
	}
	// If any glyph is .notdef (0), hand off to fallbackFace for CJK/symbols.
	for i := 0; i < gc; i++ {
		if e.glyphIdx[i] == 0 {
			return 0, 0, false
		}
	}

	if cap(e.advances) < gc {
		e.advances = make([]float32, gc)
		e.offsets = make([]dwriteGlyphOffset, gc)
	}
	e.advances = e.advances[:gc]
	e.offsets = e.offsets[:gc]

	emBits := uintptr(math.Float32bits(float32(sz)))
	hr, _, _ := syscall.SyscallN(
		e.analyzer.vtbl.GetGlyphPlacements,
		uintptr(unsafe.Pointer(e.analyzer)),
		uintptr(unsafe.Pointer(&e.u16Buf[0])),
		uintptr(unsafe.Pointer(&e.clusterMap[0])),
		uintptr(unsafe.Pointer(&e.textProps[0])),
		uintptr(uint32(textLen)),
		uintptr(unsafe.Pointer(&e.glyphIdx[0])),
		uintptr(unsafe.Pointer(&e.glyphProps[0])),
		uintptr(uint32(gc)),
		uintptr(unsafe.Pointer(face)),
		emBits, // arg #10 (stack slot) -> safe via SyscallN on Windows x64
		0,      // isSideways
		0,      // isRightToLeft
		uintptr(unsafe.Pointer(&e.latnScript)),
		uintptr(unsafe.Pointer(&e.localeUTF16[0])),
		0, // features
		0, // featureRangeLengths
		0, // featureRanges
		uintptr(unsafe.Pointer(&e.advances[0])),
		uintptr(unsafe.Pointer(&e.offsets[0])),
	)
	if dwHRFailed(hr) {
		return 0, 0, false
	}

	// Apply Real Zalo PC body { letter-spacing: .2px } between adjacent
	// typographic clusters (bit 4 of DWRITE_SHAPING_GLYPH_PROPERTIES is
	// isClusterStart), keeping combining diacritics glued to their base.
	const clusterStartBit = uint16(1 << 4)
	for i := 1; i < gc; i++ {
		if e.glyphProps[i]&clusterStartBit != 0 && e.advances[i-1] > 0 {
			e.advances[i-1] += float32(uiLetterSpacingPx)
		}
	}

	var total float64
	for i := 0; i < gc; i++ {
		total += float64(e.advances[i])
	}
	return gc, total, true
}

func (e *dwEngine) measurePlain(s string, style, sz int) (int, bool) {
	slot, italic, synthBold := resolveFontSlot(style, sz)
	if slot == 2 || s == "" || sz <= 0 {
		return 0, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return 0, false
	}
	face, err := e.ensureFaceLocked(slot, italic, synthBold)
	if err != nil {
		return 0, false
	}
	_, total, ok := e.shapeLocked(s, face, sz)
	if !ok {
		return 0, false
	}
	return max(0, int(math.Ceil(total))), true
}

func (e *dwEngine) rasterPlain(s string, style, sz int, scale float64, fg, bg uint32, hasBG bool) (nativeRasterResult, bool) {
	slot, italic, synthBold := resolveFontSlot(style, sz)
	if slot == 2 || s == "" || sz <= 0 {
		return nativeRasterResult{}, false
	}
	if scale < 1.0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		scale = 1.0
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nativeRasterResult{}, false
	}
	face, err := e.ensureFaceLocked(slot, italic, synthBold)
	if err != nil {
		return nativeRasterResult{}, false
	}
	gc, totalAdv, ok := e.shapeLocked(s, face, sz)
	if !ok || gc == 0 {
		return nativeRasterResult{}, false
	}
	advPx := max(0, int(math.Ceil(totalAdv)))

	run := dwriteGlyphRun{
		fontFace:      face,
		fontEmSize:    float32(sz),
		glyphCount:    uint32(gc),
		glyphIndices:  &e.glyphIdx[0],
		glyphAdvances: &e.advances[0],
		glyphOffsets:  &e.offsets[0],
		isSideways:    0,
		bidiLevel:     0,
	}

	var xformPtr uintptr
	var xform dwriteMatrix
	if math.Abs(scale-1.0) > 0.001 {
		xform = dwriteMatrix{m11: float32(scale), m22: float32(scale)}
		xformPtr = uintptr(unsafe.Pointer(&xform))
	}

	// Request 3x1 horizontal subpixel supersampling via DirectWrite ClearType
	// analysis and average (aR+aG+aB)/3 into a 175-level smooth grayscale alpha
	// mask (matching Real Zalo PC CSS filter: grayscale(0); -webkit-font-smoothing:
	// antialiased; text-shadow: 0 0 0 var(--BA30)) with zero chromatic fringes.
	subpixel3x1 := true
	aaMode := uint32(dwriteTextAntialiasModeClearType)
	texType := uint32(dwriteTextureClearType3x1)

	var analysis *dwGlyphRunAnalysis
	// IDWriteFactory2::CreateGlyphRunAnalysis puts all float32 args on the stack
	// (args 8 & 9), so syscall.SyscallN is 100% Windows x64 ABI compliant.
	hr, _, _ := syscall.SyscallN(
		e.factory.vtbl.CreateGlyphRunAnalysis2,
		uintptr(unsafe.Pointer(e.factory)),
		uintptr(unsafe.Pointer(&run)),
		xformPtr,
		uintptr(dwriteRenderingModeNaturalSymmetric),
		uintptr(dwriteMeasuringModeNatural),
		uintptr(dwriteGridFitModeDefault),
		uintptr(aaMode),
		0, // baselineOriginX = 0.0f
		0, // baselineOriginY = 0.0f
		uintptr(unsafe.Pointer(&analysis)),
	)
	if dwHRFailed(hr) || analysis == nil {
		// Defensive fallback to 1x1 grayscale if ClearType analysis is unavailable.
		subpixel3x1 = false
		aaMode = dwriteTextAntialiasModeGrayscale
		texType = dwriteTextureAliased1x1
		hr, _, _ = syscall.SyscallN(
			e.factory.vtbl.CreateGlyphRunAnalysis2,
			uintptr(unsafe.Pointer(e.factory)),
			uintptr(unsafe.Pointer(&run)),
			xformPtr,
			uintptr(dwriteRenderingModeNaturalSymmetric),
			uintptr(dwriteMeasuringModeNatural),
			uintptr(dwriteGridFitModeDefault),
			uintptr(aaMode),
			0,
			0,
			uintptr(unsafe.Pointer(&analysis)),
		)
		if dwHRFailed(hr) || analysis == nil {
			return nativeRasterResult{}, false
		}
	}
	defer dwRelease(unsafe.Pointer(analysis))

	var bounds dwRect
	hr, _, _ = syscall.SyscallN(
		analysis.vtbl.GetAlphaTextureBounds,
		uintptr(unsafe.Pointer(analysis)),
		uintptr(texType),
		uintptr(unsafe.Pointer(&bounds)),
	)
	if dwHRFailed(hr) {
		return nativeRasterResult{}, false
	}

	bw := int(bounds.right - bounds.left)
	bh := int(bounds.bottom - bounds.top)
	if bw <= 0 || bh <= 0 {
		// Whitespace-only run: return a tiny transparent 1x1 texture with valid advance.
		logW := max(1, advPx)
		logH := max(1, sz)
		im := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		return nativeRasterResult{
			img:     im,
			pw:      1,
			ph:      1,
			logW:    logW,
			logH:    logH,
			adv:     advPx,
			origX:   0,
			baseY:   0,
			precomp: false,
		}, true
	}

	strideBytes := bw
	if subpixel3x1 {
		strideBytes = bw * 3
	}
	needAlpha := strideBytes * bh
	if needAlpha <= 0 || needAlpha > 16<<20 {
		return nativeRasterResult{}, false
	}
	if cap(e.alphaBuf) < needAlpha {
		alloc := max(needAlpha, 16<<10)
		e.alphaBuf = make([]byte, alloc)
	}
	alpha := e.alphaBuf[:needAlpha]
	hr, _, _ = syscall.SyscallN(
		analysis.vtbl.CreateAlphaTexture,
		uintptr(unsafe.Pointer(analysis)),
		uintptr(texType),
		uintptr(unsafe.Pointer(&bounds)),
		uintptr(unsafe.Pointer(&alpha[0])),
		uintptr(uint32(needAlpha)),
	)
	if dwHRFailed(hr) {
		return nativeRasterResult{}, false
	}
	// Cap retained scratch slice if an extraordinarily wide run grew it past 256 KB.
	defer func() {
		if cap(e.alphaBuf) > 256<<10 {
			e.alphaBuf = nil
		}
	}()

	// Add 1px transparent safety pad around the glyph box so oblique overhang and
	// tall stacked Vietnamese diacritics never clip at edges.
	const pad = 1
	pw := bw + pad*2
	ph := bh + pad*2
	origX := pad - int(bounds.left)
	baseY := pad - int(bounds.top)

	// Ensure oblique runs report width strictly wider than un-sheared advance
	// so callers and tests relying on italic overhang budget never clip.
	if italic {
		minItalPW := int(math.Ceil(float64(advPx)*scale)) + max(2, int(math.Ceil(scale*2)))
		if pw < minItalPW {
			pw = minItalPW
		}
	}

	im := image.NewNRGBA(image.Rect(0, 0, pw, ph))
	lightOnDark := isLightOnDarkText(fg, bg, hasBG)

	if subpixel3x1 {
		lut := &e.grayLUTDarkOnLight
		if lightOnDark {
			lut = &e.grayLUTLightOnDark
		}
		for y := 0; y < bh; y++ {
			srcRow := alpha[y*strideBytes : (y+1)*strideBytes]
			dstRow := im.Pix[(y+pad)*im.Stride:]
			for x := 0; x < bw; x++ {
				sum := int(srcRow[x*3]) + int(srcRow[x*3+1]) + int(srcRow[x*3+2])
				if sum == 0 {
					continue
				}
				a := lut[sum]
				if a == 0 {
					continue
				}
				off := (x + pad) * 4
				dstRow[off] = 255
				dstRow[off+1] = 255
				dstRow[off+2] = 255
				dstRow[off+3] = a
			}
		}
	} else {
		lut := srgbAlphaLUT(lightOnDark)
		for y := 0; y < bh; y++ {
			srcRow := alpha[y*bw : (y+1)*bw]
			dstRow := im.Pix[(y+pad)*im.Stride:]
			for x := 0; x < bw; x++ {
				a := srcRow[x]
				if a == 0 {
					continue
				}
				off := (x + pad) * 4
				dstRow[off] = 255
				dstRow[off+1] = 255
				dstRow[off+2] = 255
				dstRow[off+3] = lut[a]
			}
		}
	}

	logW := max(1, int(math.Ceil(float64(pw)/scale)))
	logH := max(1, int(math.Ceil(float64(ph)/scale)))
	if italic && logW <= advPx {
		logW = advPx + 1
	}

	return nativeRasterResult{
		img:     im,
		pw:      pw,
		ph:      ph,
		logW:    logW,
		logH:    logH,
		adv:     advPx,
		origX:   origX,
		baseY:   baseY,
		precomp: false,
	}, true
}

// nativeRasterPlainDirectWrite exposes DirectWrite rasterization cleanly for
// paint.go and Windows unit tests.
func nativeRasterPlain(s string, style, sz int, scale float64, fg, bg uint32, hasBG bool) (nativeRasterResult, bool) {
	eng := getDirectWrite()
	if eng == nil {
		return nativeRasterResult{}, false
	}
	return eng.rasterPlain(s, style, sz, scale, fg, bg, hasBG)
}

func nativeMeasurePlain(s string, style, sz int) (int, bool) {
	eng := getDirectWrite()
	if eng == nil {
		return 0, false
	}
	return eng.measurePlain(s, style, sz)
}

func runDirectWriteLifecycleCheck(sample string) (ctRes, grayRes nativeRasterResult, err error) {
	eng, err := newDirectWriteEngine()
	if err != nil {
		return nativeRasterResult{}, nativeRasterResult{}, err
	}
	defer func() {
		eng.Close()
		eng.Close() // idempotent double-Close must never panic
	}()
	var ok bool
	ctRes, ok = eng.rasterPlain(sample, 0, 15, 1.0, 0x081b3a, 0xffffff, true)
	if !ok {
		return nativeRasterResult{}, nativeRasterResult{}, errors.New("DirectWrite ClearType rasterPlain returned ok=false")
	}
	grayRes, ok = eng.rasterPlain(sample, 0, 15, 1.0, 0x081b3a, 0, false)
	if !ok {
		return nativeRasterResult{}, nativeRasterResult{}, errors.New("DirectWrite Grayscale rasterPlain returned ok=false")
	}
	return ctRes, grayRes, nil
}
