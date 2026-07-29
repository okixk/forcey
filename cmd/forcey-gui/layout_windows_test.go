package main

import "testing"

func TestScaleDIPAtCommonWindowsScales(t *testing.T) {
	tests := []struct {
		dpi  uint32
		want int32
	}{
		{dpi: 96, want: 210},
		{dpi: 120, want: 263},
		{dpi: 144, want: 315},
		{dpi: 192, want: 420},
	}
	for _, test := range tests {
		if got := scaleDIP(210, test.dpi); got != test.want {
			t.Errorf("scaleDIP(210, %d) = %d, want %d", test.dpi, got, test.want)
		}
	}
}

func TestMinimumLayoutFitsLongButtonLabels(t *testing.T) {
	const (
		margin          = int32(24)
		backgroundWidth = int32(156)
		buttonGap       = int32(10)
		stopWidth       = int32(210)
	)
	contentWidth := minClientWidthDIP - 2*margin
	buttonGroupWidth := backgroundWidth + buttonGap + stopWidth
	if buttonGroupWidth > contentWidth {
		t.Fatalf("button group needs %d DIPs but minimum content width is %d", buttonGroupWidth, contentWidth)
	}

	buttonY := minClientHeightDIP - margin - 32
	pathHeight := (buttonY - 14) - 177
	if pathHeight < 27 {
		t.Fatalf("minimum path field height is %d DIPs, want at least 27", pathHeight)
	}
}
