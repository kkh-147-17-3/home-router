package ddns

import "testing"

func TestEnableKeepsAddress(t *testing.T) {
	m := NewManager(false, "", "", "", "", "", false, "")
	m.UpdateIP("192.0.2.1")
	m.Reconfigure(true, "custom", "example.test", "", "", "", false, "https://example.test")
	if m.Status().LastIP != "192.0.2.1" || m.Status().LastSuccessIP != "" {
		t.Fatal(m.Status())
	}
}
