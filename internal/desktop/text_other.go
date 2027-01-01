//go:build !windows

package desktop

const uiLetterSpacingPx = 0.2

func nativeTextAvailable() bool {
	return false
}

func nativeMeasurePlain(s string, style, sz int) (int, bool) {
	return 0, false
}

func nativeRasterPlain(s string, style, sz int, scale float64, fg, bg uint32, hasBG bool) (nativeRasterResult, bool) {
	return nativeRasterResult{}, false
}

func runDirectWriteLifecycleCheck(sample string) (ctRes, grayRes nativeRasterResult, err error) {
	return nativeRasterResult{}, nativeRasterResult{}, nil
}
