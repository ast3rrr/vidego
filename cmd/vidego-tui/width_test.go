package main

import (
	"testing"

	"charm.land/lipgloss/v2"
)

func TestPlaceholderWidth(t *testing.T) {
	for _, l := range kittyCells(0x123456, 12, 3) {
		if w := lipgloss.Width(l); w != 12 {
			t.Errorf("a row of 12 placeholders is %d wide", w)
		}
	}
	for _, l := range halfBlocks(tiny(), 7, 2) {
		if w := lipgloss.Width(l); w != 7 {
			t.Errorf("a row of 7 half blocks is %d wide", w)
		}
	}
}
