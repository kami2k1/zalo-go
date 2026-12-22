package main

import "strings"

// With no local icon font, map the icon slots to plain text symbols. Keep
// action names, hit targets and accessibility labels unchanged.
func init() {
	if _, err := files.Open("assets/zalo-font.ttf"); err == nil {
		return
	}
	mapping := []struct {
		terms string
		glyph rune
	}{
		{"camera_off video_off", 'X'}, {"close cancel clear reject", '×'},
		{"check done tick accept", '✓'}, {"search find", '?'}, {"more dot menu", '…'},
		{"back left prev", '←'}, {"forward next right send", '→'},
		{"arrow_down down download", '↓'}, {"arrow_up up upload", '↑'},
		{"add plus new", '+'}, {"delete remove minus", '−'},
		{"info detail", 'i'}, {"favorite star", '*'}, {"chat message reply", 'M'},
		{"call phone", 'T'}, {"photo image camera picture", 'P'}, {"music audio mic", '♪'},
		{"video play", '>'}, {"sync refresh", '↔'}, {"settings setting option", 'S'},
		{"user member people group contact", '@'}, {"file attach document", 'F'},
		{"lock private hidden", '#'}, {"edit pen compose", '/'}, {"notification bell", '!'},
	}
	for name := range icons {
		key := strings.ToLower(name)
		icons[name] = '•'
	match:
		for _, row := range mapping {
			for _, term := range strings.Fields(row.terms) {
				if strings.Contains(key, term) {
					icons[name] = row.glyph
					break match
				}
			}
		}
	}
}
