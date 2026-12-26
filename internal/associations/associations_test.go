package associations

import "testing"

func TestSnapshotNormalizesAndDeduplicatesExtensions(t *testing.T) {
	got := snapshot([]string{"jpg", " .JPG ", "png", "", ".png"}, func(ext string) string { return ext + " app" })
	if len(got) != 2 || got[0] != (Entry{".jpg", ".jpg app"}) || got[1] != (Entry{".png", ".png app"}) {
		t.Fatalf("snapshot() = %#v", got)
	}
}

func TestSettingsURL(t *testing.T) {
	if got := settingsURL(true); got != "ms-settings:defaultapps?registeredAppUser=FreeView" {
		t.Fatalf("installed app settings = %q", got)
	}
	if got := settingsURL(false); got != "ms-settings:defaultapps" {
		t.Fatalf("SettingsURL() = %q", got)
	}
}
