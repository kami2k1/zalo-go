// Package filedialog opens native file and folder choosers without SDL state.
package filedialog

import "strings"

func MediaSaveFilters(ext string) []string {
	ext = strings.ToLower(ext)
	if ext == "mp4" || ext == "mov" || ext == "webm" {
		return []string{"MP4 Files", "*.mp4", "All Files", "*.*"}
	}
	if ext == "png" || ext == "jpeg" || ext == "gif" || ext == "webp" {
		return []string{strings.ToUpper(ext) + " Files", "*." + ext, "JPG Files", "*.jpg"}
	}
	return []string{"JPG Files", "*.jpg"}
}
