package httpapi

import "testing"

func TestViteHashedAssetNames(t *testing.T) {
	for name, want := range map[string]bool{
		"index-BsAD--lx.js":       true,
		"JournalPage-CarEgmDm.js": true,
		"index-5nR58sOx.css":      true,
		"logo-transparent.png":    false,
		"background-image.png":    false,
		"logo.png":                false,
	} {
		if got := viteHashed(name); got != want {
			t.Errorf("viteHashed(%q)=%t, want %t", name, got, want)
		}
	}
}
